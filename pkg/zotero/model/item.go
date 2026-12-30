package model

import (
	"encoding/json/v2"
	"fmt"
	"time"

	"emperror.dev/errors"
)

// StringOrBool decodes JSON string values and coerces non-string values (such
// as false returned by Zotero for empty dates) to an empty string.
type StringOrBool string

// UnmarshalJSON implements json.Unmarshaler for StringOrBool.
func (sb *StringOrBool) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		s = ""
	}
	*sb = StringOrBool(s)
	return nil
}

// ItemMeta holds server-generated metadata for a Zotero item.
type ItemMeta struct {
	CreatedByUser  User         `json:"createdByUser"`
	CreatorSummary string       `json:"creatorSummary,omitempty"`
	ParsedDate     StringOrBool `json:"parsedDate,omitempty"`
	NumChildren    int64        `json:"numChildren,omitempty"`
}

// ItemTag represents a single tag attached to an item (type 0 = manual, 1 = automatic).
type ItemTag struct {
	Tag  string `json:"tag"`
	Type int64  `json:"type,omitempty"`
}

// Relations maps Zotero relation predicates to lists of target URIs. It accepts
// either a JSON object or an empty JSON array when unmarshaling.
type Relations map[string]ZoteroStringList

// MarshalJSON encodes a nil Relations map as "{}" for Zotero API compatibility.
func (rl Relations) MarshalJSON() ([]byte, error) {
	if rl == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(map[string]ZoteroStringList(rl))
}

// UnmarshalJSON decodes either a JSON object or an empty array into Relations.
func (rl *Relations) UnmarshalJSON(data []byte) error {
	var i any
	if err := json.Unmarshal(data, &i); err != nil {
		return err
	}
	switch d := i.(type) {
	case map[string]any:
		*rl = Relations{}
		for key, val := range d {
			var zsl ZoteroStringList
			valBytes, err := json.Marshal(val)
			if err != nil {
				return err
			}
			if err := json.Unmarshal(valBytes, &zsl); err != nil {
				return err
			}
			(*rl)[key] = zsl
		}
	case []any:
		if len(d) > 0 {
			return errors.New(fmt.Sprintf("invalid object list for type Relations - %s", string(data)))
		}
		*rl = Relations{}
	}
	return nil
}

// ItemDataPerson represents a single creator entry (author, editor, etc.) on an item.
type ItemDataPerson struct {
	CreatorType string `json:"creatorType"`
	FirstName   string `json:"firstName,omitempty"`
	LastName    string `json:"lastName,omitempty"`
	Name        string `json:"name,omitempty"`
}

// ItemDataBase contains the metadata fields shared by all Zotero item types.
type ItemDataBase struct {
	Key          string           `json:"key,omitempty"`
	Version      int64            `json:"version,omitzero"`
	ItemType     string           `json:"itemType"`
	Tags         []ItemTag        `json:"tags"`
	Relations    Relations        `json:"relations"`
	ParentItem   string           `json:"parentItem,omitempty"`
	Collections  []string         `json:"collections,omitempty"`
	DateAdded    string           `json:"dateAdded,omitempty"`
	DateModified string           `json:"dateModified,omitempty"`
	Creators     []ItemDataPerson `json:"creators,omitempty"`
}

// Item represents a Zotero library item together with local sync tracking,
// attachment checksum, legacy ID mapping, and backup timestamp metadata.
type Item struct {
	Key     string      `json:"key"`
	Version int64       `json:"version"`
	Library Library     `json:"library"`
	Links   any         `json:"links,omitempty"`
	Meta    ItemMeta    `json:"meta"`
	Data    ItemGeneric `json:"data"`
	Trashed bool        `json:"-"`
	Deleted bool        `json:"-"`
	Status  SyncStatus  `json:"-"`
	MD5     string      `json:"-"`
	OldId   string      `json:"-"`
	Gitlab  *time.Time  `json:"-"`
}

// ItemGitlab is the JSON backup format written for an item.
type ItemGitlab struct {
	LibraryId int64       `json:"libraryid"`
	Key       string      `json:"id"`
	Data      ItemGeneric `json:"data"`
	Meta      ItemMeta    `json:"meta"`
}
