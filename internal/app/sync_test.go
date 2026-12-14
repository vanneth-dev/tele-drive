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
