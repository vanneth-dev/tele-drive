package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"localdrive/internal/app"
	"localdrive/internal/database"
	"localdrive/internal/envconfig"
	"localdrive/internal/platform"
	webassets "localdrive/web"
)

const appName = "TeleDrive"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return runServe(nil)
	}
	switch args[0] {
	case "serve":
		return runServe(args[1:])
	case "open", "url":
		return runOpen(args[1:])
	case "stop":
		return runStop(args[1:])
	case "service":
		return runService(args[1:])
	case "setup":
		return runSetup(args[1:])
	case "config", "env":
		return runEnv(args[1:])
	case "update":
		return runUpdate(args[1:])
	case "uninstall":
		return runUninstall(args[1:])
	case "version", "--version", "-v":
		runVersion()
		return nil
	case "add-folder":
		return runAddFolder(args[1:])
	case "s3":
		return runS3(args[1:])
	case "-h", "--help", "help":
		printUsage()
		return nil
	default:
		if args[0][0] == '-' {
			return runServe(args)
		}
		printUsage()
		return fmt.Errorf("unknown command: %s", args[0])
	}
}

func printUsage() {
	fmt.Println(`TeleDrive - Local Telegram Drive & S3 Gateway

Usage:
  drive [serve] [--port 8765] [--s3-port 9000] [--data-dir <dir>] [--no-browser] [--no-setup]
  drive open [--no-browser] [--data-dir <dir>]
  drive service <install|uninstall|status|start|stop> [--data-dir <dir>]
  drive stop [--data-dir <dir>]
  drive --version
  drive update [--check] [--yes] [--data-dir <dir>]
  drive uninstall [--yes] [--purge-data] [--data-dir <dir>]
  drive setup [--data-dir <dir>]
  drive config [edit|show|path|set KEY=VALUE] [--data-dir <dir>]
  drive add-folder <path> [--remote <cloud-prefix>] [--mode bidirectional|backup] [--drive <drive-id>] [--data-dir <dir>]
  drive s3 create-key [--label <label>] [--data-dir <dir>]
  drive s3 list-keys [--data-dir <dir>]
  drive s3 revoke-key <access-key-id> [--data-dir <dir>]`)
}

func resolveDataDir(override string) (string, error) {
	if override != "" {
		if err := os.MkdirAll(override, 0o700); err != nil {
			return "", err
		}
		return override, nil
	}
	return platform.AppDataDir(appName)
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	port := fs.Int("port", 0, "Loopback HTTP port for the web UI (default from PORT in .env or 8765)")
	s3Port := fs.Int("s3-port", 0, "Loopback HTTP port for the S3 gateway (default from S3_PORT in .env or 9000)")
	dataDirFlag := fs.String("data-dir", "", "Override application data directory")
	noBrowser := fs.Bool("no-browser", false, "Do not open browser automatically")
	noSetup := fs.Bool("no-setup", false, "Skip interactive first-run .env prompt")
	if err := fs.Parse(args); err != nil {
		return err
	}

	dataDir, err := resolveDataDir(*dataDirFlag)
	if err != nil {
		return err
	}
	if !*noSetup {
		if err := maybePromptFirstRunEnv(dataDir); err != nil {
			return err
		}
	}
	loadAppEnv(dataDir)

	resolvedPort := *port
	if resolvedPort == 0 {
		resolvedPort = envconfig.EnvInt("PORT", envconfig.DefaultPort)
	}
	resolvedS3Port := *s3Port
	if resolvedS3Port == 0 {
		resolvedS3Port = envconfig.EnvInt("S3_PORT", envconfig.DefaultS3Port)
	}

	webFS, err := webassets.DistFS()
	if err != nil {
		return err
	}

	// If TeleDrive is already running in the background for this dataDir, reuse it and open its local token URL!
	if rt, ok := readRunningRuntime(dataDir); ok {
		fmt.Printf("TeleDrive is already running in the background (PID %d) on http://127.0.0.1:%d\n", rt.PID, rt.Port)
		fmt.Printf("Open this URL to sign in locally:\n  %s\n", rt.BootstrapURL)
		if !*noBrowser {
			_ = platform.OpenBrowser(rt.BootstrapURL)
		}
		return nil
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", resolvedPort))
	if err != nil {
		return fmt.Errorf("failed to bind 127.0.0.1:%d: %w (tip: run `drive config set PORT=8766` or `drive setup`)", resolvedPort, err)
	}
	actualPort := ln.Addr().(*net.TCPAddr).Port

	dbCfg := database.ConfigFromEnv(filepath.Join(dataDir, "teledrive.sqlite"))
	application, err := app.New(app.Options{
		DataDir:  dataDir,
		DBConfig: &dbCfg,
		Port:     actualPort,
		S3Port:   resolvedS3Port,
		WebFS:    webFS,
	})
	if err != nil {
		ln.Close()
		return err
	}
	fmt.Printf("Database driver: %s\n", dbCfg.Type)

	bootstrapURL := fmt.Sprintf("http://127.0.0.1:%d/api/auth/bootstrap?token=%s", actualPort, application.AuthRepo.BootstrapToken())
	_ = writeRuntimeState(dataDir, actualPort, bootstrapURL)
	defer removeRuntimeState(dataDir)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := application.BackupSvc.Start(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: backup watcher failed to start: %v\n", err)
	}
	if err := application.S3Svc.StartIfEnabled(); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: S3 gateway failed to auto-start: %v\n", err)
	}

	srv := &http.Server{
		Handler:           application.Router,
		ReadHeaderTimeout: 30 * time.Second,
	}

	fmt.Printf("TeleDrive is running on http://127.0.0.1:%d\n", actualPort)
	fmt.Printf("Open this URL to sign in locally:\n  %s\n", bootstrapURL)
	fmt.Printf("Closing the browser tab keeps active backups running.\n")
	fmt.Printf("To stop TeleDrive: %s\n", platform.StopServiceInstructions(os.Getpid()))

	go func() {
		if err := application.Telegram.StartSaved(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "Telegram auto-connect notice: %v\n", err)
		}
	}()

	if !*noBrowser {
		_ = platform.OpenBrowser(bootstrapURL)
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
	case err := <-errCh:
		if err != nil {
			return err
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	return application.Close(shutdownCtx)
}

func runAddFolder(args []string) error {
	fs := flag.NewFlagSet("add-folder", flag.ContinueOnError)
	driveID := fs.String("drive", "", "Target drive ID (defaults to primary drive)")
	remotePrefix := fs.String("remote", "", "Cloud folder prefix to sync with (default: backups/<folder-name>)")
	syncMode := fs.String("mode", "bidirectional", "Sync mode: bidirectional (PC <=> Cloud <=> PC) or backup (PC -> Cloud)")
	dataDirFlag := fs.String("data-dir", "", "Override application data directory")

	// Allow flags either before or after <path>, e.g. `drive add-folder TeleDrive --remote backups/shared`.
	var flagArgs, posArgs []string
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			flagArgs = append(flagArgs, args[i])
			if !strings.Contains(args[i], "=") && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		} else {
			posArgs = append(posArgs, args[i])
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}
	if len(posArgs) < 1 {
		return errors.New("usage: drive add-folder <path> [--remote <cloud-prefix>] [--mode bidirectional|backup] [--drive <drive-id>]")
	}
	folderPath := posArgs[0]

	dataDir, err := resolveDataDir(*dataDirFlag)
	if err != nil {
		return err
	}
	loadAppEnv(dataDir)
	dbCfg := database.ConfigFromEnv(filepath.Join(dataDir, "teledrive.sqlite"))
	application, err := app.New(app.Options{DataDir: dataDir, DBConfig: &dbCfg})
	if err != nil {
		return err
	}
	defer application.Close(context.Background())

	targetDriveID := *driveID
	if targetDriveID == "" {
		d, err := application.DriveSvc.GetDefault()
		if err != nil {
			return errors.New("no drive configured yet; launch `drive serve` and complete first-run setup first")
		}
		targetDriveID = d.ID
	}

	folder, err := application.BackupSvc.ApproveFolderWithOptions(targetDriveID, folderPath, *remotePrefix, *syncMode)
	if err != nil {
		return err
	}
	fmt.Printf("Approved sync folder:\n  ID:     %s\n  Drive:  %s\n  Local:  %s\n  Cloud:  %s\n  Mode:   %s\n",
		folder.ID, folder.DriveID, folder.LocalPath, folder.RemotePrefix, folder.SyncMode)
	return nil
}

func runS3(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: drive s3 <create-key|list-keys|revoke-key>")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "create-key":
		fs := flag.NewFlagSet("s3 create-key", flag.ContinueOnError)
		label := fs.String("label", "cli-key", "Optional label for this S3 access key")
		dataDirFlag := fs.String("data-dir", "", "Override application data directory")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		dataDir, err := resolveDataDir(*dataDirFlag)
		if err != nil {
			return err
		}
		loadAppEnv(dataDir)
		dbCfg := database.ConfigFromEnv(filepath.Join(dataDir, "teledrive.sqlite"))
	application, err := app.New(app.Options{DataDir: dataDir, DBConfig: &dbCfg})
		if err != nil {
			return err
		}
		defer application.Close(context.Background())

		key, err := application.S3Svc.CreateKey(*label)
		if err != nil {
			return err
		}
		fmt.Printf("Created S3 access key (secret stored in OS keyring; save this now, it will not be shown again):\n")
		fmt.Printf("  Access Key ID:     %s\n", key.AccessKeyID)
		fmt.Printf("  Secret Access Key: %s\n", key.SecretAccessKey)
		fmt.Printf("  Label:             %s\n", key.Label)
		return nil

	case "list-keys":
		fs := flag.NewFlagSet("s3 list-keys", flag.ContinueOnError)
		dataDirFlag := fs.String("data-dir", "", "Override application data directory")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		dataDir, err := resolveDataDir(*dataDirFlag)
		if err != nil {
			return err
		}
		loadAppEnv(dataDir)
		dbCfg := database.ConfigFromEnv(filepath.Join(dataDir, "teledrive.sqlite"))
	application, err := app.New(app.Options{DataDir: dataDir, DBConfig: &dbCfg})
		if err != nil {
			return err
		}
		defer application.Close(context.Background())

		keys, err := application.S3Svc.ListKeys()
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			fmt.Println("No S3 access keys configured.")
			return nil
		}
		for _, k := range keys {
			status := "active"
			if k.RevokedAt != "" {
				status = "revoked (" + k.RevokedAt + ")"
			}
			fmt.Printf("%s  label=%q  status=%s  created=%s\n", k.AccessKeyID, k.Label, status, k.CreatedAt)
		}
		return nil

	case "revoke-key":
		fs := flag.NewFlagSet("s3 revoke-key", flag.ContinueOnError)
		dataDirFlag := fs.String("data-dir", "", "Override application data directory")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return errors.New("usage: drive s3 revoke-key <access-key-id>")
		}
		dataDir, err := resolveDataDir(*dataDirFlag)
		if err != nil {
			return err
		}
		loadAppEnv(dataDir)
		dbCfg := database.ConfigFromEnv(filepath.Join(dataDir, "teledrive.sqlite"))
	application, err := app.New(app.Options{DataDir: dataDir, DBConfig: &dbCfg})
		if err != nil {
			return err
		}
		defer application.Close(context.Background())

		if err := application.S3Svc.RevokeKey(fs.Arg(0)); err != nil {
			return err
		}
		fmt.Printf("Revoked S3 access key: %s\n", fs.Arg(0))
		return nil

	default:
		return fmt.Errorf("unknown s3 subcommand: %s", sub)
	}
}
