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
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/je4/utils/v2/pkg/zLogger"
	"github.com/je4/zsync/v2/pkg/zotero/model"
	"github.com/je4/zsync/v2/pkg/zotero/storage"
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

func meta2string(values []Value, sep string) string {
	res := []string{}
	for _, v := range values {
		res = append(res, fmt.Sprintf("%v", v.Value))
	}
	return strings.Join(res, sep)
}

func main() {
	cfgfile := flag.String("c", "/etc/form2zotero.toml", "location of config file")
	flag.Parse()
	config := LoadConfig(*cfgfile)

	// get database connection handle
	sourceDB, err := sql.Open(config.FormDB.ServerType, config.FormDB.DSN)
	if err != nil {
		log.Fatalf("error opening database: %v", err)
	}
	defer sourceDB.Close()

	// Open doesn't open a connection. Validate DSN data:
	err = sourceDB.Ping()
	if err != nil {
		log.Fatalf("error pinging database: %v", err)
	}

	logger, lf := createLogger(config.Logfile, config.Loglevel)
	if lf != nil {
		defer lf.Close()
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

	form := &Form{
		sourceDB: sourceDB,
		storage:  zotStorage,
		log:      logger,
	}

	t2zot, err := form.GetTypes()
	if err != nil {
		logger.Error().Msgf("%v", err)
		return
	}

	logger.Info().Msgf("%v", t2zot)

	for key, zoterogroup := range t2zot {
		form.IterateObjects(key, zoterogroup, func(obj *Object) error {
			logger.Info().Msgf("%v", obj)
			for key, vals := range obj.Metadata {
				form.log.Info().Msgf("%s: %v", key, vals)
			}

			item, err := form.storage.GetItemByOldid(ctx, zoterogroup, fmt.Sprintf("%v", obj.Objectid))
			if err != nil {
				return fmt.Errorf("cannot load item by oldid #%v - %v: %w", zoterogroup, obj.Objectid, err)
			}

			itemData := model.ItemGeneric{}
			itemData.ItemType = "document"
			itemData.Relations = make(map[string]model.ZoteroStringList)
			itemData.Creators = []model.ItemDataPerson{}

			if titles, ok := obj.Metadata["title"]; ok {
				itemData.Title = meta2string(titles, " - ")
			}
			if abstracts, ok := obj.Metadata["abstract"]; ok {
				itemData.AbstractNote = meta2string(abstracts, "; ")
			}
			if projectends, ok := obj.Metadata["projectend"]; ok {
				itemData.Date = meta2string(projectends, "; ")
			}
			if links, ok := obj.Metadata["link"]; ok {
				itemData.Url = meta2string(links, "; ")
			}
			if shorttitles, ok := obj.Metadata["shorttitle"]; ok {
				itemData.ShortTitle = meta2string(shorttitles, "; ")
			}
			if subheadings, ok := obj.Metadata["subheading"]; ok {
				itemData.Extra = "Subheading: " + meta2string(subheadings, "\nSubheading: ")
			}
			if projectpartners, ok := obj.Metadata["projectpartner"]; ok {
				for _, pp := range projectpartners {
					itemData.Creators = append(itemData.Creators, model.ItemDataPerson{
						CreatorType: "contributor",
						Name:        fmt.Sprintf("%v", pp.Value),
					})
				}
			}
			if clientorganizations, ok := obj.Metadata["clientorganization"]; ok {
				for _, co := range clientorganizations {
					itemData.Creators = append(itemData.Creators, model.ItemDataPerson{
						CreatorType: "sponsor",
						Name:        fmt.Sprintf("%v", co.Value),
					})
				}
			}
			if leaders, ok := obj.Metadata["leader"]; ok {
				re := regexp.MustCompile(`^([^,]+), *([^,]+)$`)
				for _, l := range leaders {
					str := fmt.Sprintf("%v", l.Value)
					matches := re.FindStringSubmatch(str)
					if len(matches) == 3 {
						itemData.Creators = append(itemData.Creators, model.ItemDataPerson{
							CreatorType: "author",
							LastName:    matches[1],
							FirstName:   matches[2],
						})
					} else {
						itemData.Creators = append(itemData.Creators, model.ItemDataPerson{
							CreatorType: "author",
							Name:        str,
						})
					}
				}
			}
			if tags, ok := obj.Metadata["tag"]; ok {
				for _, tag := range tags {
					ts := strings.Split(fmt.Sprintf("%v", tag.Value), ",")
					for _, t := range ts {
						t = strings.TrimSpace(t)
						itemData.Tags = append(itemData.Tags, model.ItemTag{
							Tag: t,
						})
					}
				}
			}

			itemMeta := model.ItemMeta{}

			if item == nil {
				item, err = form.storage.CreateItem(ctx, zoterogroup, &itemData, &itemMeta, fmt.Sprintf("%v", obj.Objectid))
				if err != nil {
					return fmt.Errorf("cannot create item #%v - %v: %w", zoterogroup, obj.Objectid, err)
				}
			} else {
				item.Data = itemData
				item.Data.Version = item.Version
				item.Status = model.SyncStatus_Modified
				item.Data.Key = item.Key
				if err := form.storage.UpdateItem(ctx, zoterogroup, item); err != nil {
					return fmt.Errorf("cannot update item %v: %w", item.Key, err)
				}
			}

			form.log.Info().Msgf("%v", item)

			if err := obj.IterateFiles(func(f *File) error {
				item2, err := form.storage.GetItemByOldid(ctx, zoterogroup, fmt.Sprintf("%v-%v", obj.Objectid, f.Masterid))
				if err != nil {
					return fmt.Errorf("cannot load item by oldid #%v - %v-%v: %w", zoterogroup, obj.Objectid, f.Masterid, err)
				}

				itemData := model.ItemGeneric{}
				itemData.ItemType = "attachment"
				itemData.LinkMode = "linked_url"
				itemData.Relations = make(map[string]model.ZoteroStringList)
				itemData.Creators = []model.ItemDataPerson{}
				itemData.Tags = []model.ItemTag{}
				itemData.Note = f.Note

				itemData.Title = f.Signature
				itemData.Url = fmt.Sprintf("https://ba14ns21403-sec1.fhnw.ch/mediasrv/%v/%v/master", f.Collection, f.Signature)
				itemData.ParentItem = item.Key

				itemMeta := model.ItemMeta{}

				if item2 == nil {
					item2, err = form.storage.CreateItem(ctx, zoterogroup, &itemData, &itemMeta, fmt.Sprintf("%v-%v", obj.Objectid, f.Masterid))
					if err != nil {
						return fmt.Errorf("cannot create item #%v - %v: %w", zoterogroup, obj.Objectid, err)
					}
				} else {
					item2.Data = itemData
					item2.Data.Version = item2.Version
					item2.Status = model.SyncStatus_Modified
					item2.Data.Key = item2.Key
					if err := form.storage.UpdateItem(ctx, zoterogroup, item2); err != nil {
						return fmt.Errorf("cannot update item %v: %w", item2.Key, err)
					}
				}

				return nil
			}); err != nil {
				return fmt.Errorf("cannot iterate files of %v: %w", obj, err)
			}

			return nil
		})
	}
}
