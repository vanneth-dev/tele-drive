package app_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"localdrive/internal/app"
	"localdrive/internal/modules/backup"
	"localdrive/internal/telegram"
)

func TestBidirectionalSyncBetweenTwoPCs(t *testing.T) {
	ctx := context.Background()
	sharedCloud := telegram.NewFakeClient()

	// Set up PC(1)
	pc1App, err := app.New(app.Options{
		DataDir:  t.TempDir(),
		Port:     8765,
		Keyring:  newMemKeyring(),
		Telegram: sharedCloud,
	})
	if err != nil {
		t.Fatalf("pc1 app.New: %v", err)
	}
	defer pc1App.Close(ctx)

	if err := sharedCloud.Start(ctx, 12345, "0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := sharedCloud.LoginPhone(ctx, "+15551234567"); err != nil {
		t.Fatalf("LoginPhone: %v", err)
	}
	if err := sharedCloud.LoginCode(ctx, "12345"); err != nil {
		t.Fatalf("LoginCode: %v", err)
	}
	ch, drivePC1, err := pc1App.AuthSvc.CreateChannel(ctx, "Shared Sync Cloud")
	if err != nil {
		t.Fatalf("pc1 AuthSvc.CreateChannel: %v", err)
	}

	// Set up PC(2) connected to the exact same Telegram cloud channel (separate local DB & data dir)
	pc2App, err := app.New(app.Options{
		DataDir:  t.TempDir(),
		Port:     8766,
		Keyring:  newMemKeyring(),
		Telegram: sharedCloud,
	})
	if err != nil {
		t.Fatalf("pc2 app.New: %v", err)
	}
	defer pc2App.Close(ctx)

	_, drivePC2, err := pc2App.AuthSvc.SelectChannel(ctx, ch.ID)
	if err != nil {
		t.Fatalf("pc2 AuthSvc.SelectChannel: %v", err)
	}

	pc1Dir := t.TempDir()
	pc2Dir := t.TempDir()

	// Both PCs point to the same cloud prefix even though their local folder names differ
	pc1Folder, err := pc1App.BackupSvc.ApproveFolderWithOptions(drivePC1.ID, pc1Dir, "backups/shared-work", backup.SyncModeBidirectional)
	if err != nil {
		t.Fatalf("pc1 ApproveFolderWithOptions: %v", err)
	}
	pc2Folder, err := pc2App.BackupSvc.ApproveFolderWithOptions(drivePC2.ID, pc2Dir, "backups/shared-work", backup.SyncModeBidirectional)
	if err != nil {
		t.Fatalf("pc2 ApproveFolderWithOptions: %v", err)
	}

	// 1. PC(1) creates notes.txt -> Cloud -> PC(2) downloads it
	v1 := []byte("hello from PC 1")
	if err := os.WriteFile(filepath.Join(pc1Dir, "notes.txt"), v1, 0o600); err != nil {
		t.Fatal(err)
	}
	res1, err := pc1App.BackupSvc.SyncFolder(ctx, pc1Folder.ID)
	if err != nil || res1.Uploaded != 1 || res1.Errors != 0 {
		t.Fatalf("pc1 initial sync failed: res=%+v err=%v", res1, err)
	}

	res2, err := pc2App.BackupSvc.SyncFolder(ctx, pc2Folder.ID)
	if err != nil || res2.Downloaded != 1 || res2.Errors != 0 {
		t.Fatalf("pc2 initial pull failed: res=%+v err=%v", res2, err)
	}
	gotPC2, err := os.ReadFile(filepath.Join(pc2Dir, "notes.txt"))
	if err != nil || !bytes.Equal(gotPC2, v1) {
		t.Fatalf("pc2 notes.txt mismatch: got=%q err=%v", string(gotPC2), err)
	}

	// 2. PC(2) edits notes.txt and adds sub/photo.txt -> Cloud -> PC(1) pulls both
	v2 := []byte("updated by PC 2")
	photoBytes := []byte("binary-photo-data-from-pc2")
	if err := os.WriteFile(filepath.Join(pc2Dir, "notes.txt"), v2, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pc2Dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pc2Dir, "sub", "photo.txt"), photoBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	res2, err = pc2App.BackupSvc.SyncFolder(ctx, pc2Folder.ID)
	if err != nil || res2.Uploaded != 2 || res2.Errors != 0 {
		t.Fatalf("pc2 push failed: res=%+v err=%v", res2, err)
	}
	res1, err = pc1App.BackupSvc.SyncFolder(ctx, pc1Folder.ID)
	if err != nil || res1.Downloaded != 2 || res1.Errors != 0 {
		t.Fatalf("pc1 pull failed: res=%+v err=%v", res1, err)
	}
	gotPC1Notes, err := os.ReadFile(filepath.Join(pc1Dir, "notes.txt"))
	if err != nil || !bytes.Equal(gotPC1Notes, v2) {
		t.Fatalf("pc1 notes.txt mismatch: got=%q err=%v", string(gotPC1Notes), err)
	}
	gotPC1Photo, err := os.ReadFile(filepath.Join(pc1Dir, "sub", "photo.txt"))
	if err != nil || !bytes.Equal(gotPC1Photo, photoBytes) {
		t.Fatalf("pc1 sub/photo.txt mismatch: got=%q err=%v", string(gotPC1Photo), err)
	}

	// 3. PC(1) deletes sub/photo.txt -> Cloud Trash -> PC(2) removes local copy
	if err := os.Remove(filepath.Join(pc1Dir, "sub", "photo.txt")); err != nil {
		t.Fatal(err)
	}
	res1, err = pc1App.BackupSvc.SyncFolder(ctx, pc1Folder.ID)
	if err != nil || res1.Deleted != 1 || res1.Errors != 0 {
		t.Fatalf("pc1 delete sync failed: res=%+v err=%v", res1, err)
	}
	res2, err = pc2App.BackupSvc.SyncFolder(ctx, pc2Folder.ID)
	if err != nil || res2.Deleted != 1 || res2.Errors != 0 {
		t.Fatalf("pc2 delete propagation failed: res=%+v err=%v", res2, err)
	}
	if _, err := os.Stat(filepath.Join(pc2Dir, "sub", "photo.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected pc2 sub/photo.txt to be deleted, stat err=%v", err)
	}

	// 4. Concurrent conflict: both PC(1) and PC(2) edit notes.txt without syncing in between
	pc1Edit := []byte("pc1 concurrent edit")
	pc2Edit := []byte("pc2 concurrent edit")
	if err := os.WriteFile(filepath.Join(pc1Dir, "notes.txt"), pc1Edit, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pc2Dir, "notes.txt"), pc2Edit, 0o600); err != nil {
		t.Fatal(err)
	}
	res1, err = pc1App.BackupSvc.SyncFolder(ctx, pc1Folder.ID)
	if err != nil || res1.Uploaded != 1 {
		t.Fatalf("pc1 conflict upload failed: res=%+v err=%v", res1, err)
	}
	res2, err = pc2App.BackupSvc.SyncFolder(ctx, pc2Folder.ID)
	if err != nil || res2.Conflicts != 1 || res2.Downloaded != 1 {
		t.Fatalf("pc2 conflict resolution failed: res=%+v err=%v", res2, err)
	}

	// PC(2) must have PC(1)'s version at notes.txt AND a .conflict- copy preserving PC(2)'s edit
	gotMain, err := os.ReadFile(filepath.Join(pc2Dir, "notes.txt"))
	if err != nil || !bytes.Equal(gotMain, pc1Edit) {
		t.Fatalf("expected pc1 edit in notes.txt, got=%q err=%v", string(gotMain), err)
	}
	entries, err := os.ReadDir(pc2Dir)
	if err != nil {
		t.Fatal(err)
	}
	foundConflict := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "notes.conflict-") && strings.HasSuffix(e.Name(), ".txt") {
			b, err := os.ReadFile(filepath.Join(pc2Dir, e.Name()))
			if err == nil && bytes.Equal(b, pc2Edit) {
				foundConflict = true
			}
		}
	}
	if !foundConflict {
		t.Fatalf("expected conflict copy preserving pc2 edit in %s", pc2Dir)
	}

	// 5. Re-approving an already approved local folder updates remote prefix/mode idempotently (no UNIQUE constraint error)
	updatedFolder, err := pc1App.BackupSvc.ApproveFolderWithOptions(drivePC1.ID, pc1Dir, "backups/renamed-shared", backup.SyncModeBidirectional)
	if err != nil {
		t.Fatalf("re-ApproveFolderWithOptions failed: %v", err)
	}
	if updatedFolder.ID != pc1Folder.ID || updatedFolder.RemotePrefix != "backups/renamed-shared" {
		t.Fatalf("expected same folder ID %s with updated remote prefix, got %+v", pc1Folder.ID, updatedFolder)
	}
}

func TestCloudPermanentDeleteAndFolderDeletePropagateToSyncedDevices(t *testing.T) {
	ctx := context.Background()
	sharedCloud := telegram.NewFakeClient()

	macApp, err := app.New(app.Options{
		DataDir:  t.TempDir(),
		Port:     8767,
		Keyring:  newMemKeyring(),
		Telegram: sharedCloud,
	})
	if err != nil {
		t.Fatalf("mac app.New: %v", err)
	}
	defer macApp.Close(ctx)

	if err := sharedCloud.Start(ctx, 12345, "0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := sharedCloud.LoginPhone(ctx, "+15551234567"); err != nil {
		t.Fatalf("LoginPhone: %v", err)
	}
	if err := sharedCloud.LoginCode(ctx, "12345"); err != nil {
		t.Fatalf("LoginCode: %v", err)
	}
	ch, macDrive, err := macApp.AuthSvc.CreateChannel(ctx, "TeleDrive Smart Delete Cloud")
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	linuxApp, err := app.New(app.Options{
		DataDir:  t.TempDir(),
		Port:     8768,
		Keyring:  newMemKeyring(),
		Telegram: sharedCloud,
	})
	if err != nil {
		t.Fatalf("linux app.New: %v", err)
	}
	defer linuxApp.Close(ctx)

	_, linuxDrive, err := linuxApp.AuthSvc.SelectChannel(ctx, ch.ID)
	if err != nil {
		t.Fatalf("SelectChannel: %v", err)
	}

	macDir := t.TempDir()
	linuxDir := t.TempDir()

	macFolder, err := macApp.BackupSvc.ApproveFolderWithOptions(macDrive.ID, macDir, "backups/TeleDrive", backup.SyncModeBidirectional)
	if err != nil {
		t.Fatalf("mac ApproveFolderWithOptions: %v", err)
	}
	linuxFolder, err := linuxApp.BackupSvc.ApproveFolderWithOptions(linuxDrive.ID, linuxDir, "backups/TeleDrive", backup.SyncModeBidirectional)
	if err != nil {
		t.Fatalf("linux ApproveFolderWithOptions: %v", err)
	}

	// Create files on Mac: one standalone file + one inside a subfolder
	if err := os.WriteFile(filepath.Join(macDir, "report.txt"), []byte("v1 report"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(macDir, "album"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(macDir, "album", "pic1.jpg"), []byte("pic1"), 0o600); err != nil {
		t.Fatal(err)
	}

	if res, err := macApp.BackupSvc.SyncFolder(ctx, macFolder.ID); err != nil || res.Uploaded != 2 {
		t.Fatalf("mac initial sync: res=%+v err=%v", res, err)
	}
	if res, err := linuxApp.BackupSvc.SyncFolder(ctx, linuxFolder.ID); err != nil || res.Downloaded != 2 {
		t.Fatalf("linux initial sync: res=%+v err=%v", res, err)
	}

	// 1. Permanently delete report.txt from Cloud (no trash tombstone remains!) -> Linux must delete it, NOT resurrect it!
	reportEntry, err := macApp.FilesSvc.GetByPath(macDrive.ID, "backups/TeleDrive/report.txt")
	if err != nil {
		t.Fatalf("GetByPath report.txt: %v", err)
	}
	if err := macApp.FilesSvc.PermanentDelete(ctx, macDrive.ID, reportEntry.ID); err != nil {
		t.Fatalf("PermanentDelete report.txt: %v", err)
	}

	resLinux, err := linuxApp.BackupSvc.SyncFolder(ctx, linuxFolder.ID)
	if err != nil || resLinux.Deleted != 1 || resLinux.Uploaded != 0 {
		t.Fatalf("expected linux to delete permanently-removed cloud file (not re-upload): res=%+v err=%v", resLinux, err)
	}
	if _, err := os.Stat(filepath.Join(linuxDir, "report.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected report.txt to be removed on linux, stat err=%v", err)
	}
	if _, err := linuxApp.FilesSvc.GetByPath(linuxDrive.ID, "backups/TeleDrive/report.txt"); err == nil {
		t.Fatalf("report.txt was resurrected in cloud!")
	}

	// 2. Trash the entire "album" folder in Cloud Web UI -> Linux must delete album/pic1.jpg AND prune empty album dir!
	albumFolder, err := macApp.FilesSvc.GetByPath(macDrive.ID, "backups/TeleDrive/album")
	if err != nil {
		t.Fatalf("GetByPath album folder: %v", err)
	}
	if _, err := macApp.FilesSvc.Trash(ctx, macDrive.ID, albumFolder.ID); err != nil {
		t.Fatalf("Trash album folder: %v", err)
	}

	resLinux, err = linuxApp.BackupSvc.SyncFolder(ctx, linuxFolder.ID)
	if err != nil || resLinux.Deleted != 1 || resLinux.Uploaded != 0 {
		t.Fatalf("expected linux to delete trashed folder contents: res=%+v err=%v", resLinux, err)
	}
	if _, err := os.Stat(filepath.Join(linuxDir, "album", "pic1.jpg")); !os.IsNotExist(err) {
		t.Fatalf("expected album/pic1.jpg to be removed on linux, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(linuxDir, "album")); !os.IsNotExist(err) {
		t.Fatalf("expected empty album folder to be pruned on linux, stat err=%v", err)
	}
}

func TestLocalAndCloudFolderRenameMove(t *testing.T) {
	ctx := context.Background()
	sharedCloud := telegram.NewFakeClient()

	macApp, err := app.New(app.Options{
		DataDir:  t.TempDir(),
		Port:     8769,
		Keyring:  newMemKeyring(),
		Telegram: sharedCloud,
	})
	if err != nil {
		t.Fatalf("mac app.New: %v", err)
	}
	defer macApp.Close(ctx)

	if err := sharedCloud.Start(ctx, 12345, "0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := sharedCloud.LoginPhone(ctx, "+15551234567"); err != nil {
		t.Fatalf("LoginPhone: %v", err)
	}
	if err := sharedCloud.LoginCode(ctx, "12345"); err != nil {
		t.Fatalf("LoginCode: %v", err)
	}
	ch, macDrive, err := macApp.AuthSvc.CreateChannel(ctx, "Rename Sync Cloud")
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	linuxApp, err := app.New(app.Options{
		DataDir:  t.TempDir(),
		Port:     8770,
		Keyring:  newMemKeyring(),
		Telegram: sharedCloud,
	})
	if err != nil {
		t.Fatalf("linux app.New: %v", err)
	}
	defer linuxApp.Close(ctx)

	_, linuxDrive, err := linuxApp.AuthSvc.SelectChannel(ctx, ch.ID)
	if err != nil {
		t.Fatalf("SelectChannel: %v", err)
	}

	macDir := t.TempDir()
	linuxDir := t.TempDir()

	macFolder, err := macApp.BackupSvc.ApproveFolderWithOptions(macDrive.ID, macDir, "backups/TeleDrive", backup.SyncModeBidirectional)
	if err != nil {
		t.Fatal(err)
	}
	linuxFolder, err := linuxApp.BackupSvc.ApproveFolderWithOptions(linuxDrive.ID, linuxDir, "backups/TeleDrive", backup.SyncModeBidirectional)
	if err != nil {
		t.Fatal(err)
	}

	// Create drafts/spec.md on Mac and sync to Cloud + Linux
	if err := os.MkdirAll(filepath.Join(macDir, "drafts"), 0o700); err != nil {
		t.Fatal(err)
	}
	specData := []byte("important specification content")
	if err := os.WriteFile(filepath.Join(macDir, "drafts", "spec.md"), specData, 0o600); err != nil {
		t.Fatal(err)
	}
	if res, err := macApp.BackupSvc.SyncFolder(ctx, macFolder.ID); err != nil || res.Uploaded != 1 {
		t.Fatalf("mac initial sync: res=%+v err=%v", res, err)
	}
	origCloudFile, err := macApp.FilesSvc.GetByPath(macDrive.ID, "backups/TeleDrive/drafts/spec.md")
	if err != nil {
		t.Fatalf("GetByPath orig: %v", err)
	}
	if res, err := linuxApp.BackupSvc.SyncFolder(ctx, linuxFolder.ID); err != nil || res.Downloaded != 1 {
		t.Fatalf("linux initial sync: res=%+v err=%v", res, err)
	}

	// 1. Rename folder locally on Mac: drafts -> final (and rename spec.md -> spec-v2.md)
	if err := os.Rename(filepath.Join(macDir, "drafts"), filepath.Join(macDir, "final")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(macDir, "final", "spec.md"), filepath.Join(macDir, "final", "spec-v2.md")); err != nil {
		t.Fatal(err)
	}
	resMac, err := macApp.BackupSvc.SyncFolder(ctx, macFolder.ID)
	if err != nil || resMac.Uploaded != 0 || resMac.Deleted != 0 || resMac.Errors != 0 {
		t.Fatalf("expected in-place rename (0 upload, 0 delete), got res=%+v err=%v", resMac, err)
	}

	// Cloud must have the SAME file ID at the new path, and the old empty 'drafts' folder must be pruned!
	movedCloudFile, err := macApp.FilesSvc.GetByPath(macDrive.ID, "backups/TeleDrive/final/spec-v2.md")
	if err != nil {
		t.Fatalf("expected renamed file in cloud: %v", err)
	}
	if movedCloudFile.ID != origCloudFile.ID {
		t.Fatalf("expected same FileID %s after rename, got %s", origCloudFile.ID, movedCloudFile.ID)
	}
	if _, err := macApp.FilesSvc.GetByPath(macDrive.ID, "backups/TeleDrive/drafts"); err == nil {
		t.Fatalf("expected old empty 'drafts' folder to be pruned in cloud")
	}

	// 2. Cloud folder rename: rename backups/TeleDrive/final -> backups/TeleDrive/published
	finalFolder, err := macApp.FilesSvc.GetByPath(macDrive.ID, "backups/TeleDrive/final")
	if err != nil {
		t.Fatalf("GetByPath final folder: %v", err)
	}
	if _, err := macApp.FilesSvc.Rename(ctx, macDrive.ID, finalFolder.ID, "backups/TeleDrive/final/sub"); err == nil {
		t.Fatalf("expected error when moving folder into itself")
	}
	if _, err := macApp.FilesSvc.Rename(ctx, macDrive.ID, finalFolder.ID, "backups/TeleDrive/published"); err != nil {
		t.Fatalf("Rename folder in cloud failed: %v", err)
	}
	if _, err := macApp.FilesSvc.GetByPath(macDrive.ID, "backups/TeleDrive/published/spec-v2.md"); err != nil {
		t.Fatalf("expected child file to move with renamed folder: %v", err)
	}

	// 3. Linux syncs and gets published/spec-v2.md with old drafts/ removed!
	resLinux, err := linuxApp.BackupSvc.SyncFolder(ctx, linuxFolder.ID)
	if err != nil || resLinux.Errors != 0 {
		t.Fatalf("linux sync after renames failed: res=%+v err=%v", resLinux, err)
	}
	got, err := os.ReadFile(filepath.Join(linuxDir, "published", "spec-v2.md"))
	if err != nil || !bytes.Equal(got, specData) {
		t.Fatalf("expected linux published/spec-v2.md, got=%q err=%v", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(linuxDir, "drafts")); !os.IsNotExist(err) {
		t.Fatalf("expected old linux drafts dir to be removed, stat err=%v", err)
	}
}

func TestCaseOnlyRenameAndRepeatedTrashSamePath(t *testing.T) {
	ctx := context.Background()
	sharedCloud := telegram.NewFakeClient()

	a, err := app.New(app.Options{
		DataDir:  t.TempDir(),
		Port:     8771,
		Keyring:  newMemKeyring(),
		Telegram: sharedCloud,
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer a.Close(ctx)

	if err := sharedCloud.Start(ctx, 12345, "0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if err := sharedCloud.LoginPhone(ctx, "+15551234567"); err != nil {
		t.Fatal(err)
	}
	if err := sharedCloud.LoginCode(ctx, "12345"); err != nil {
		t.Fatal(err)
	}
	_, drv, err := a.AuthSvc.CreateChannel(ctx, "Case & Trash Test")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Case-only rename ("god nha" -> "God Nha") must succeed without self-collision.
	f1, err := a.FilesSvc.CreateFolder(ctx, drv.ID, "backups/god nha")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	renamed, err := a.FilesSvc.Rename(ctx, drv.ID, f1.ID, "backups/God Nha")
	if err != nil {
		t.Fatalf("case-only Rename failed: %v", err)
	}
	if renamed.FullPath != "backups/God Nha" {
		t.Fatalf("expected backups/God Nha, got %s", renamed.FullPath)
	}

	// 2. Trash "God Nha", recreate "God Nha", and trash it again -> must NOT hit UNIQUE constraint!
	if _, err := a.FilesSvc.Trash(ctx, drv.ID, renamed.ID); err != nil {
		t.Fatalf("first Trash failed: %v", err)
	}
	f2, err := a.FilesSvc.CreateFolder(ctx, drv.ID, "backups/God Nha")
	if err != nil {
		t.Fatalf("recreate folder failed: %v", err)
	}
	if _, err := a.FilesSvc.Trash(ctx, drv.ID, f2.ID); err != nil {
		t.Fatalf("second Trash at same path failed: %v", err)
	}
}

func TestGlobalSyncEmptyFoldersAndZeroDownloadCloudRename(t *testing.T) {
	ctx := context.Background()
	sharedCloud := telegram.NewFakeClient()

	macApp, err := app.New(app.Options{
		DataDir:  t.TempDir(),
		Port:     8772,
		Keyring:  newMemKeyring(),
		Telegram: sharedCloud,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer macApp.Close(ctx)

	if err := sharedCloud.Start(ctx, 12345, "0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	if err := sharedCloud.LoginPhone(ctx, "+15551234567"); err != nil {
		t.Fatal(err)
	}
	if err := sharedCloud.LoginCode(ctx, "12345"); err != nil {
		t.Fatal(err)
	}
	ch, macDrive, err := macApp.AuthSvc.CreateChannel(ctx, "Global Sync Cloud")
	if err != nil {
		t.Fatal(err)
	}

	linuxApp, err := app.New(app.Options{
		DataDir:  t.TempDir(),
		Port:     8773,
		Keyring:  newMemKeyring(),
		Telegram: sharedCloud,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer linuxApp.Close(ctx)

	_, linuxDrive, err := linuxApp.AuthSvc.SelectChannel(ctx, ch.ID)
	if err != nil {
		t.Fatal(err)
	}

	macDir := t.TempDir()
	linuxDir := t.TempDir()

	macFolder, err := macApp.BackupSvc.ApproveFolderWithOptions(macDrive.ID, macDir, "backups/TeleDrive", backup.SyncModeBidirectional)
	if err != nil {
		t.Fatal(err)
	}
	linuxFolder, err := linuxApp.BackupSvc.ApproveFolderWithOptions(linuxDrive.ID, linuxDir, "backups/TeleDrive", backup.SyncModeBidirectional)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Empty folder created on Mac syncs to Cloud and Linux!
	if err := os.MkdirAll(filepath.Join(macDir, "EmptyProject", "Sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := macApp.BackupSvc.SyncFolder(ctx, macFolder.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := linuxApp.BackupSvc.SyncFolder(ctx, linuxFolder.ID); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(linuxDir, "EmptyProject", "Sub")); err != nil || !info.IsDir() {
		t.Fatalf("expected empty folder EmptyProject/Sub on linux, err=%v", err)
	}

	// 2. Delete empty folder on Linux -> trashed in Cloud -> removed on Mac!
	if err := os.RemoveAll(filepath.Join(linuxDir, "EmptyProject")); err != nil {
		t.Fatal(err)
	}
	if _, err := linuxApp.BackupSvc.SyncFolder(ctx, linuxFolder.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := macApp.BackupSvc.SyncFolder(ctx, macFolder.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(macDir, "EmptyProject")); !os.IsNotExist(err) {
		t.Fatalf("expected EmptyProject to be deleted on mac, stat err=%v", err)
	}

	// 3. Cloud -> Local rename/move does os.Rename locally with ZERO re-download!
	payload := []byte("large-video-placeholder-bytes-for-zero-download-rename")
	if err := os.MkdirAll(filepath.Join(macDir, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(macDir, "docs", "report.txt"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if res, err := macApp.BackupSvc.SyncFolder(ctx, macFolder.ID); err != nil || res.Uploaded != 1 {
		t.Fatalf("mac upload: res=%+v err=%v", res, err)
	}
	if res, err := linuxApp.BackupSvc.SyncFolder(ctx, linuxFolder.ID); err != nil || res.Downloaded != 1 {
		t.Fatalf("linux initial download: res=%+v err=%v", res, err)
	}

	// Rename docs/report.txt -> archive/Report.txt in Cloud
	fileEntry, err := macApp.FilesSvc.GetByPath(macDrive.ID, "backups/TeleDrive/docs/report.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := macApp.FilesSvc.Rename(ctx, macDrive.ID, fileEntry.ID, "backups/TeleDrive/archive/Report.txt"); err != nil {
		t.Fatal(err)
	}

	resLinux, err := linuxApp.BackupSvc.SyncFolder(ctx, linuxFolder.ID)
	if err != nil || resLinux.Downloaded != 0 || resLinux.Uploaded != 0 || resLinux.Errors != 0 {
		t.Fatalf("expected zero-download local rename on linux, got res=%+v err=%v", resLinux, err)
	}
	got, err := os.ReadFile(filepath.Join(linuxDir, "archive", "Report.txt"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("expected archive/Report.txt on linux, got=%q err=%v", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(linuxDir, "docs", "report.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected old docs/report.txt to be moved away on linux")
	}
}
