package app

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"

	"localdrive/internal/crypto"
	"localdrive/internal/database"
	"localdrive/internal/middleware"
	"localdrive/internal/modules/agents"
	"localdrive/internal/modules/auth"
	"localdrive/internal/modules/backup"
	"localdrive/internal/modules/drive"
	"localdrive/internal/modules/envcfg"
	"localdrive/internal/modules/files"
	"localdrive/internal/modules/s3"
	"localdrive/internal/modules/transfers"
	"localdrive/internal/platform"
	"localdrive/internal/telegram"
)

type Options struct {
	DataDir     string
	DBConfig    *database.Config
	Port        int
	S3Port      int
	Keyring     platform.Keyring
	Telegram    telegram.Adapter
	AgentRunner agents.CLIRunner
	WebFS       fs.FS
}

type App struct {
	DB          *database.DB
	CryptoSvc   *crypto.Service
	Telegram    telegram.Adapter
	AuthRepo    *auth.Repository
	AuthSvc     *auth.Service
	DriveSvc    *drive.Service
	FilesSvc    *files.Service
	TransferSvc *transfers.Service
	BackupSvc   *backup.Service
	S3Svc       *s3.Service
	AgentsSvc   *agents.Service
	Router      *gin.Engine
}

func New(opts Options) (*App, error) {
	gin.SetMode(gin.ReleaseMode)

	var dbCfg database.Config
	if opts.DBConfig != nil {
		dbCfg = *opts.DBConfig
	} else {
		dbCfg = database.Config{
			Type:       database.DialectSQLite,
			SQLitePath: filepath.Join(opts.DataDir, "teledrive.sqlite"),
		}
	}
	db, err := database.OpenWithConfig(dbCfg)
	if err != nil {
		return nil, err
	}

	kr := opts.Keyring
	if kr == nil {
		kr = platform.OSKeyring{}
	}
	cryptoSvc := crypto.NewService(kr)

	tg := opts.Telegram
	if tg == nil {
		tg = telegram.NewGotdClient(opts.DataDir, cryptoSvc)
	}

	tempDir := filepath.Join(opts.DataDir, "tmp")

	authRepo := auth.NewRepository()
	driveRepo := drive.NewRepository(db)
	filesRepo := files.NewRepository(db)
	transfersRepo := transfers.NewRepository()
	backupRepo := backup.NewRepository(db)
	s3Repo := s3.NewRepository(db)
	agentsRepo := agents.NewRepository(db)

	driveSvc := drive.NewService(driveRepo, tg, cryptoSvc)
	_ = driveSvc.RegisterAllowedChannels()

	transferSvc := transfers.NewService(transfersRepo)
	filesSvc := files.NewService(filesRepo, driveSvc, tg, cryptoSvc, transferSvc, tempDir)
	authSvc := auth.NewService(authRepo, tg, driveSvc)
	backupSvc := backup.NewService(backupRepo, filesSvc)
	filesSvc.SetMutationHook(func(_ string) {
		backupSvc.TriggerSync()
	})
	if notifier, ok := tg.(telegram.ChannelUpdateNotifier); ok {
		notifier.SetChannelUpdateHandler(func(_ string) {
			backupSvc.TriggerSync()
		})
	}
	s3Svc := s3.NewService(s3Repo, driveSvc, filesSvc, kr, tempDir, opts.S3Port)
	agentsSvc := agents.NewService(agentsRepo, filesSvc, tg, opts.AgentRunner, opts.DataDir)

	router := gin.New()
	router.Use(gin.Recovery())
	router.Use(middleware.LoopbackSecurity(opts.Port, authRepo))

	api := router.Group("/api")
	authCtrl := auth.NewController(authSvc)
	auth.RegisterPublicRoutes(api, authCtrl)

	protected := api.Group("")
	protected.Use(middleware.RequireLocalAuth(authRepo))
	auth.RegisterProtectedRoutes(protected, authCtrl)
	drive.RegisterRoutes(protected, drive.NewController(driveSvc))
	files.RegisterRoutes(protected, files.NewController(filesSvc))
	transfers.RegisterRoutes(protected, transfers.NewController(transferSvc))
	backup.RegisterRoutes(protected, backup.NewController(backupSvc))
	s3.RegisterAdminRoutes(protected, s3.NewController(s3Svc))
	envcfg.RegisterRoutes(protected, envcfg.NewController(opts.DataDir))
	agents.RegisterRoutes(protected, agents.NewController(agentsSvc))

	if opts.WebFS != nil {
		mountSPA(router, opts.WebFS)
	}

	return &App{
		DB:          db,
		CryptoSvc:   cryptoSvc,
		Telegram:    tg,
		AuthRepo:    authRepo,
		AuthSvc:     authSvc,
		DriveSvc:    driveSvc,
		FilesSvc:    filesSvc,
		TransferSvc: transferSvc,
		BackupSvc:   backupSvc,
		S3Svc:       s3Svc,
		AgentsSvc:   agentsSvc,
		Router:      router,
	}, nil
}

func (a *App) Close(ctx context.Context) error {
	a.BackupSvc.Stop()
	_ = a.S3Svc.StopGateway(ctx)
	_ = a.Telegram.Close()
	return a.DB.Close()
}

func mountSPA(router *gin.Engine, dist fs.FS) {
	fileServer := http.FileServer(http.FS(dist))
	router.NoRoute(func(ctx *gin.Context) {
		reqPath := ctx.Request.URL.Path
		if strings.HasPrefix(reqPath, "/api/") {
			ctx.JSON(http.StatusNotFound, gin.H{"error": "endpoint not found"})
			return
		}
		clean := strings.TrimPrefix(reqPath, "/")
		if clean != "" {
			if f, err := dist.Open(clean); err == nil {
				info, statErr := f.Stat()
				f.Close()
				if statErr == nil && !info.IsDir() {
					fileServer.ServeHTTP(ctx.Writer, ctx.Request)
					return
				}
			}
		}
		indexFile, err := dist.Open("index.html")
		if err != nil {
			ctx.Status(http.StatusNotFound)
			return
		}
		defer indexFile.Close()
		b, err := io.ReadAll(indexFile)
		if err != nil {
			ctx.Status(http.StatusInternalServerError)
			return
		}
		ctx.Data(http.StatusOK, "text/html; charset=utf-8", b)
	})
}
