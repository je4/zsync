package model

import (
	"encoding/json/v2"
	"fmt"
	"strconv"

	"emperror.dev/errors"
)

func NewItemGeneric(itemType string) (*ItemGeneric, error) {
	return NewItemGenericWithValidator(itemType, GetItemTypeValidator())
}
func NewItemGenericWithValidator(itemType string, validator *ItemTypeValidator) (*ItemGeneric, error) {
	if !validator.HasItemType(itemType) {
		return nil, errors.Errorf("invalid item type: %s", itemType)
	}
	return &ItemGeneric{
		ItemType:    itemType,
		ExtraFields: make(map[string]string),
	}, nil
}
func NewItemGenericWithData(itemType string, data []byte) (*ItemGeneric, error) {
	return NewItemGenericWithDataValidator(itemType, data, GetItemTypeValidator())
}
func NewItemGenericWithDataValidator(itemType string, data []byte, validator *ItemTypeValidator) (*ItemGeneric, error) {
	item, err := NewItemGenericWithValidator(itemType, validator)
	if err != nil {
		return nil, err
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, item); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal item")
		}
	}
	return item, nil
}

// ItemGeneric stores the common Zotero item fields and arbitrary item-type
// fields while preserving the original JSON representation.
type ItemGeneric struct {
	ItemDataBase

	// Core common fields
	Title        string `json:"title,omitempty"`
	AbstractNote string `json:"abstractNote,omitempty"`
	Date         string `json:"date,omitempty"`
	Url          string `json:"url,omitempty"`
	Extra        string `json:"extra,omitempty"`
	ShortTitle   string `json:"shortTitle,omitempty"`

	// Attachment fields
	LinkMode    string `json:"linkMode,omitempty"`
	Note        string `json:"note,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	Charset     string `json:"charset,omitempty"`
	Filename    string `json:"filename,omitempty"`
	MD5         string `json:"md5,omitempty"`
	MTime       int64  `json:"mtime,omitzero"`

	// Dynamic schema fields
	ExtraFields map[string]string `json:"-"`
}

var knownGenericFields = []string{
	"key",
	"version",
	"itemType",
	"tags",
	"relations",
	"parentItem",
	"collections",
	"dateAdded",
	"dateModified",
	"creators",

	"title",
	"abstractNote",
	"date",
	"url",
	"extra",
	"shortTitle",

	"linkMode",
	"note",
	"contentType",
	"charset",
	"filename",
	"md5",
	"mtime",
}

type itemGenericKnown struct {
	ItemDataBase

	Title        string `json:"title,omitempty"`
	AbstractNote string `json:"abstractNote,omitempty"`
	Date         string `json:"date,omitempty"`
	Url          string `json:"url,omitempty"`
	Extra        string `json:"extra,omitempty"`
	ShortTitle   string `json:"shortTitle,omitempty"`

	LinkMode    string `json:"linkMode,omitempty"`
	Note        string `json:"note,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	Charset     string `json:"charset,omitempty"`
	Filename    string `json:"filename,omitempty"`
	MD5         string `json:"md5,omitempty"`
	MTime       int64  `json:"mtime,omitzero"`
}

func (item ItemGeneric) MarshalJSON() ([]byte, error) {
	known := itemGenericKnown{
		ItemDataBase: item.ItemDataBase,
		Title:        item.Title,
		AbstractNote: item.AbstractNote,
		Date:         item.Date,
		Url:          item.Url,
		Extra:        item.Extra,
		ShortTitle:   item.ShortTitle,
		LinkMode:     item.LinkMode,
		Note:         item.Note,
		ContentType:  item.ContentType,
		Charset:      item.Charset,
		Filename:     item.Filename,
		MD5:          item.MD5,
		MTime:        item.MTime,
	}

	if len(item.ExtraFields) == 0 {
		return json.Marshal(known)
	}

	knownBytes, err := json.Marshal(known)
	if err != nil {
		return nil, err
	}

	var m map[string]any
	if err := json.Unmarshal(knownBytes, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = make(map[string]any)
	}

	for k, v := range item.ExtraFields {
		if v != "" {
			m[k] = v
		}
	}

	return json.Marshal(m)
}

func (item *ItemGeneric) UnmarshalJSON(data []byte) error {
	var known itemGenericKnown
	if err := json.Unmarshal(data, &known); err != nil {
		return err
	}

	item.ItemDataBase = known.ItemDataBase
	item.Title = known.Title
	item.AbstractNote = known.AbstractNote
	item.Date = known.Date
	item.Url = known.Url
	item.Extra = known.Extra
	item.ShortTitle = known.ShortTitle
	item.LinkMode = known.LinkMode
	item.Note = known.Note
	item.ContentType = known.ContentType
	item.Charset = known.Charset
	item.Filename = known.Filename
	item.MD5 = known.MD5
	item.MTime = known.MTime

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	for _, f := range knownGenericFields {
		delete(raw, f)
	}

	if len(raw) > 0 {
		extra := make(map[string]string, len(raw))
		for k, v := range raw {
			if v == nil {
				continue
			}
			if s, ok := v.(string); ok {
				if s != "" {
					extra[k] = s
				}
			} else {
				extra[k] = fmt.Sprintf("%v", v)
			}
		}
		if len(extra) > 0 {
			item.ExtraFields = extra
		} else {
			item.ExtraFields = nil
		}
	} else {
		item.ExtraFields = nil
	}

	return nil
}

// GetItemType returns the Zotero item type.
func (item *ItemGeneric) GetItemType() string {
	return item.ItemType
}

func (item *ItemGeneric) ToGeneric() *ItemGeneric {
	return item
}

func (item *ItemGeneric) FromGeneric(gen *ItemGeneric) error {
	if gen == nil {
		return errors.New("cannot populate from nil ItemGeneric")
	}
	*item = *gen
	return nil
}

// Get returns a field value and whether the field is present.
func (item *ItemGeneric) Get(field string) (string, bool) {
	switch field {
	case "key":
		return item.Key, item.Key != ""
	case "version":
		return strconv.FormatInt(item.Version, 10), item.Version != 0
	case "itemType":
		return item.ItemType, item.ItemType != ""
	case "parentItem":
		return item.ParentItem, item.ParentItem != ""
	case "dateAdded":
		return item.DateAdded, item.DateAdded != ""
	case "dateModified":
		return item.DateModified, item.DateModified != ""
	case "title":
		return item.Title, item.Title != ""
	case "abstractNote":
		return item.AbstractNote, item.AbstractNote != ""
	case "date":
		return item.Date, item.Date != ""
	case "url":
		return item.Url, item.Url != ""
	case "extra":
		return item.Extra, item.Extra != ""
	case "shortTitle":
		return item.ShortTitle, item.ShortTitle != ""
	case "linkMode":
		return item.LinkMode, item.LinkMode != ""
	case "note":
		return item.Note, item.Note != ""
	case "contentType":
		return item.ContentType, item.ContentType != ""
	case "charset":
		return item.Charset, item.Charset != ""
	case "filename":
		return item.Filename, item.Filename != ""
	case "md5":
		return item.MD5, item.MD5 != ""
	case "mtime":
		return strconv.FormatInt(item.MTime, 10), item.MTime != 0
	default:
		if item.ExtraFields == nil {
			return "", false
		}
		val, ok := item.ExtraFields[field]
		return val, ok
	}
}

func (item *ItemGeneric) GetString(field string) string {
	val, _ := item.Get(field)
	return val
}

// Set assigns a raw field value.
func (item *ItemGeneric) Set(field, val string) error {
	validator := GetItemTypeValidator()
	if !validator.HasField(item.ItemType, field) {
		return errors.Errorf("field %s is not valid for item type %s", field, item.ItemType)
	}
	switch field {
	case "key":
		item.Key = val
	case "version":
		v, _ := strconv.ParseInt(val, 10, 64)
		item.Version = v
	case "itemType":
		item.ItemType = val
	case "parentItem":
		item.ParentItem = val
	case "dateAdded":
		item.DateAdded = val
	case "dateModified":
		item.DateModified = val
	case "title":
		item.Title = val
	case "abstractNote":
		item.AbstractNote = val
	case "date":
		item.Date = val
	case "url":
		item.Url = val
	case "extra":
		item.Extra = val
	case "shortTitle":
		item.ShortTitle = val
	case "linkMode":
		item.LinkMode = val
	case "note":
		item.Note = val
	case "contentType":
		item.ContentType = val
	case "charset":
		item.Charset = val
	case "filename":
		item.Filename = val
	case "md5":
		item.MD5 = val
	case "mtime":
		v, _ := strconv.ParseInt(val, 10, 64)
		item.MTime = v
	default:
		if val == "" {
			delete(item.ExtraFields, field)
		} else {
			if item.ExtraFields == nil {
				item.ExtraFields = make(map[string]string)
			}
			item.ExtraFields[field] = val
		}
	}
	return nil
}

// SetFields assigns multiple fields to their corresponding values and returns an error if any field assignment fails.
func (item *ItemGeneric) SetFields(fields map[string]string) error {
	var errs []error
	for field, val := range fields {
		if err := item.Set(field, val); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Combine(errs...)
}

// Delete removes a field from the item.
func (item *ItemGeneric) Delete(field string) {
	switch field {
	case "key":
		item.Key = ""
	case "version":
		item.Version = 0
	case "itemType":
		item.ItemType = ""
	case "parentItem":
		item.ParentItem = ""
	case "dateAdded":
		item.DateAdded = ""
	case "dateModified":
		item.DateModified = ""
	case "title":
		item.Title = ""
	case "abstractNote":
		item.AbstractNote = ""
	case "date":
		item.Date = ""
	case "url":
		item.Url = ""
	case "extra":
		item.Extra = ""
	case "shortTitle":
		item.ShortTitle = ""
	case "linkMode":
		item.LinkMode = ""
	case "note":
		item.Note = ""
	case "contentType":
		item.ContentType = ""
	case "charset":
		item.Charset = ""
	case "filename":
		item.Filename = ""
	case "md5":
		item.MD5 = ""
	case "mtime":
		item.MTime = 0
	case "tags":
		item.Tags = nil
	case "creators":
		item.Creators = nil
	case "collections":
		item.Collections = nil
	case "relations":
		item.Relations = nil
	default:
		if item.ExtraFields != nil {
			delete(item.ExtraFields, field)
		}
	}
}

// Validate checks the item against the embedded Zotero schema.
func (item *ItemGeneric) Validate() error {
	return item.ValidateWith(GetItemTypeValidator())
}

// ValidateWith checks the item against the provided ItemTypeValidator.
func (item *ItemGeneric) ValidateWith(val *ItemTypeValidator) error {
	var errs []error
	if val == nil {
		return fmt.Errorf("validator is nil")
	}
	if item.ItemType == "" {
		return fmt.Errorf("itemType is required")
	}
	if !val.HasItemType(item.ItemType) {
		return fmt.Errorf("invalid itemType %q", item.ItemType)
	}

	for _, c := range item.Creators {
		if c.CreatorType != "" && !val.HasCreatorType(item.ItemType, c.CreatorType) {
			errs = append(errs, fmt.Errorf("creatorType %q is not valid for itemType %q", c.CreatorType, item.ItemType))
		}
	}

	checkFields := []struct {
		name    string
		present bool
	}{
		{"title", item.Title != ""},
		{"abstractNote", item.AbstractNote != ""},
		{"date", item.Date != ""},
		{"url", item.Url != ""},
		{"extra", item.Extra != ""},
		{"shortTitle", item.ShortTitle != ""},
		{"linkMode", item.LinkMode != ""},
		{"note", item.Note != ""},
		{"contentType", item.ContentType != ""},
		{"charset", item.Charset != ""},
		{"filename", item.Filename != ""},
		{"md5", item.MD5 != ""},
		{"mtime", item.MTime != 0},
	}
	for _, cf := range checkFields {
		if cf.present && !val.HasField(item.ItemType, cf.name) {
			errs = append(errs, fmt.Errorf("field %q is not valid for itemType %q", cf.name, item.ItemType))
		}
	}

	for f := range item.ExtraFields {
		if !val.HasField(item.ItemType, f) {
			errs = append(errs, fmt.Errorf("field %q is not valid for itemType %q", f, item.ItemType))
		}
	}

	return errors.Combine(errs...)
}
