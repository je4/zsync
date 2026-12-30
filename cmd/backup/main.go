package main

import (
	"context"
	"flag"
	"io"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/je4/utils/v2/pkg/zLogger"
	"github.com/je4/zsync/v2/pkg/filesystem"
	"github.com/je4/zsync/v2/pkg/zotero/storage"
	"github.com/je4/zsync/v2/pkg/zotero/sync"
	"github.com/rs/zerolog"
)

func createLogger(logfile string, loglevel string) (zLogger.ZLogger, *os.File) {
	var out io.Writer = os.Stderr
	var lf *os.File
	if logfile != "" {
		var err error
		lf, err = os.OpenFile(logfile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			log.Printf("cannot open logfile %v: %v", logfile, err)
		} else {
			out = lf
		}
	}
	output := zerolog.ConsoleWriter{Out: out, TimeFormat: time.RFC3339}
	logger := zerolog.New(output).With().Timestamp().Logger().Level(zLogger.LogLevel(loglevel))
	return &logger, lf
}

type ZotField struct {
	Field     string `json:"field"`
	Localized string `json:"localized"`
}

func backup(ctx context.Context, cfg *Config, db *pgxpool.Pool, fs filesystem.FileSystem, logger zLogger.ZLogger) {
	backupFs, err := filesystem.NewLocalFs(cfg.Backup.Path, logger)
	if err != nil {
		logger.Panic().Msgf("invalid backup path %v: %v", cfg.Backup.Path, err)
	}

	zotStorage := storage.NewStorage(db, false, logger)
	syncer := sync.NewSyncer(nil, zotStorage, fs, logger)

	grps, err := zotStorage.GetGroups(ctx)
	if err != nil {
		logger.Error().Msgf("cannot load groups: %v", err)
		return
	}

	for _, grp := range grps {
		doBackup := true
		if len(cfg.Synconly) > 0 {
			doBackup = false
			for _, x := range cfg.Synconly {
				if x == grp.Id {
					doBackup = true
					break
				}
			}
		}
		if !doBackup {
			logger.Info().Msgf("ignoring group %v [%v]", grp.Data.Name, grp.Id)
			continue
		}
		if err := syncer.BackupLocal(ctx, grp, backupFs); err != nil {
			logger.Error().Msgf("cannot backup group #%v: %v", grp.Id, err)
		}
	}
}

func main() {
	cfgfile := flag.String("c", "/etc/zoterosync.toml", "location of config file")
	flag.Parse()
	cfg := LoadConfig(*cfgfile)

	// get database connection handle
	db, err := pgxpool.New(context.Background(), cfg.DB.DSN)
	if err != nil {
		log.Fatalf("error opening database: %v", err)
	}
	defer db.Close()

	// Validate DSN connection:
	err = db.Ping(context.Background())
	if err != nil {
		log.Fatalf("error pinging database: %v", err)
	}
	logger, lf := createLogger(cfg.Logfile, cfg.Loglevel)
	if lf != nil {
		defer lf.Close()
	}

	fs, err := filesystem.NewS3Fs(cfg.S3.Endpoint, cfg.S3.AccessKeyId, cfg.S3.SecretAccessKey, cfg.S3.UseSSL)
	if err != nil {
		log.Fatalf("cannot connect to s3 instance: %v", err)
	}

	backup(context.Background(), &cfg, db, fs, logger)
}
