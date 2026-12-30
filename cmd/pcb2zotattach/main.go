package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/je4/utils/v2/pkg/zLogger"
	"github.com/je4/zsync/v2/pkg/zotero/storage"
	"github.com/rs/zerolog"
)

var zoterogroup int64 = 1624911
var mediacollection int64 = 44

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

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	// get location of config file
	cfgfile := flag.String("cfg", "/etc/pcb2zotattach.toml", "location of config file")
	flag.Parse()
	config := LoadConfig(*cfgfile)

	// create logger instance
	logger, lf := createLogger(config.Logfile, config.Loglevel)
	if lf != nil {
		defer lf.Close()
	}

	linkRegexp := regexp.MustCompile("^https://ba14ns21403.fhnw.ch/video/(open|intern)/([^/]+)$")

	// get database connection handle
	mediaserverDB, err := sql.Open(config.MediaserverDB.ServerType, config.MediaserverDB.DSN)
	if err != nil {
		log.Fatalf("error opening database: %v", err)
	}
	defer mediaserverDB.Close()

	// Open doesn't open a connection. Validate DSN data:
	err = mediaserverDB.Ping()
	if err != nil {
		log.Fatalf("error pinging database: %v", err)
	}

	// get database connection handle
	zoteroDB, err := pgxpool.New(context.Background(), config.ZoteroDB.DSN)
	if err != nil {
		panic(err.Error())
	}
	defer zoteroDB.Close()

	// Validate DSN data:
	err = zoteroDB.Ping(context.Background())
	if err != nil {
		panic(err.Error())
	}

	zotStorage := storage.NewStorage(zoteroDB, false, logger)
	ctx := context.Background()

	sqlstr := fmt.Sprintf(`SELECT "key" FROM %s.item_type_hier WHERE "library" = $1 AND "type" = $2`, config.ZoteroDB.Schema)
	rows, err := zoteroDB.Query(context.Background(), sqlstr, zoterogroup, "attachment")
	if err != nil {
		logger.Error().Msgf("cannot execute query %s - %v", sqlstr, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			logger.Error().Msg("cannot scan key")
			return
		}
		item, err := zotStorage.GetItemByKey(ctx, zoterogroup, key)
		if err != nil {
			logger.Error().Msgf("cannot load item #%v.%v", zoterogroup, key)
			return
		}
		if item == nil {
			continue
		}
		url := item.Data.Url
		logger.Info().Msg(url)
		matches := linkRegexp.FindStringSubmatch(url)
		if matches != nil {
			mediaserver := fmt.Sprintf("https://ba14ns21403-sec1.fhnw.ch/mediasrv/%v/%v/master", matches[1], matches[2])
			logger.Info().Msgf("--> %s", mediaserver)
			item.Data.Url = mediaserver

			if err := zotStorage.UpdateItem(ctx, zoterogroup, item); err != nil {
				logger.Error().Msgf("cannot update #%v.%v", zoterogroup, key)
			}
		}
	}
}
