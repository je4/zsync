package main

import (
	"database/sql"
	"encoding/json/v2"
	"fmt"
	"strings"
	"time"

	"github.com/je4/utils/v2/pkg/zLogger"
	"github.com/je4/zsync/v2/pkg/zotero/storage"
)

type Value struct {
	Type  string
	Value interface{}
}

type File struct {
	Masterid   int64
	Collection string
	Signature  string
	Mimetype   string
	Type       string
	Note       string
}

type Object struct {
	form             *Form
	Objectid         int64
	Status           string
	Deleted          bool
	Modificationdate time.Time
	Modifier         string
	Metadata         map[string][]Value
}

func (obj *Object) IterateFiles(callback func(file *File) error) error {
	sqlstr := "SELECT masterid, collection, signature, mimetype, `type`, note FROM upload.master WHERE objectid=?"
	obj.form.log.Info().Msgf("query: %s", sqlstr)
	rows, err := obj.form.sourceDB.Query(sqlstr, obj.Objectid)
	if err != nil {
		return fmt.Errorf("cannot execute query: %s: %w", sqlstr, err)
	}
	defer rows.Close()
	for rows.Next() {
		f := &File{}
		var note sql.NullString
		if err := rows.Scan(&f.Masterid, &f.Collection, &f.Signature, &f.Mimetype, &f.Type, &note); err != nil {
			return fmt.Errorf("cannot scan content: %w", err)
		}
		if note.Valid {
			f.Note = note.String
		}
		if err := callback(f); err != nil {
			return err
		}
	}
	return nil
}

type Form struct {
	sourceDB *sql.DB
	storage  *storage.Storage
	log      zLogger.ZLogger
}

func (f *Form) GetTypes() (map[int64]int64, error) {
	var t2zot = map[int64]int64{}
	sqlstr := "SELECT typeid, name, zoterogroup FROM upload.`type` WHERE zoterogroup IS NOT NULL ORDER BY typeid ASC"
	f.log.Info().Msgf("query: %s", sqlstr)
	rows, err := f.sourceDB.Query(sqlstr)
	if err != nil {
		return nil, fmt.Errorf("cannot execute query %s: %w", sqlstr, err)
	}
	defer rows.Close()
	for rows.Next() {
		var typeid int64
		var name string
		var zoterogroup sql.NullInt64
		if err := rows.Scan(&typeid, &name, &zoterogroup); err != nil {
			return nil, fmt.Errorf("cannot scan content: %w", err)
		}
		if !zoterogroup.Valid {
			continue
		}
		f.log.Info().Msgf("%s[%v] - %v", name, typeid, zoterogroup.Int64)
		t2zot[typeid] = zoterogroup.Int64
	}
	return t2zot, nil
}

func (f *Form) IterateObjects(typeid, zoterogroup int64, callback func(obj *Object) error) error {
	sqlstr := "SELECT objectid, status, deleted, modificationdate, modifier FROM upload.object WHERE typeid=?"
	f.log.Info().Msgf("query: %s", sqlstr)
	rows, err := f.sourceDB.Query(sqlstr, typeid)
	if err != nil {
		return fmt.Errorf("cannot execute query %s: %w", sqlstr, err)
	}
	defer rows.Close()
	for rows.Next() {
		obj := &Object{
			form:     f,
			Metadata: map[string][]Value{},
		}
		var modifier sql.NullString
		var moddate sql.NullString
		if err := rows.Scan(&obj.Objectid, &obj.Status, &obj.Deleted, &moddate, &modifier); err != nil {
			return fmt.Errorf("cannot scan content: %w", err)
		}
		if modifier.Valid {
			obj.Modifier = modifier.String
		}
		if moddate.Valid {
			obj.Modificationdate, _ = time.Parse("2006-01-02 15:04:05", moddate.String)
		}
		sqlstr2 := "SELECT fieldtype, name, `json` FROM upload.metadata WHERE objectid=?"
		rows3, err := f.sourceDB.Query(sqlstr2, obj.Objectid)
		if err != nil {
			return fmt.Errorf("cannot execute query %s: %w", sqlstr2, err)
		}
		defer rows3.Close()
		for rows3.Next() {
			var fieldtype string
			var name string
			var jsonstr string
			if err := rows3.Scan(&fieldtype, &name, &jsonstr); err != nil {
				return fmt.Errorf("cannot scan content: %w", err)
			}
			name = strings.ToLower(name)
			var data Value
			if err := json.Unmarshal([]byte(jsonstr), &data); err != nil {
				return fmt.Errorf("cannot unmarshal json - %s: %w", jsonstr, err)
			}
			if _, ok := obj.Metadata[name]; !ok {
				obj.Metadata[name] = []Value{}
			}
			obj.Metadata[name] = append(obj.Metadata[name], data)
		}
		if err := callback(obj); err != nil {
			return fmt.Errorf("error in callback: %w", err)
		}
	}
	return nil
}
