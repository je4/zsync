package model

import (
	"encoding/json/v2"
	"fmt"
	"strconv"

	"emperror.dev/errors"
)

// NewItemGeneric constructs an empty ItemGeneric validated against the default
// embedded Zotero schema validator.
func NewItemGeneric(itemType string) (*ItemGeneric, error) {
	return NewItemGenericWithValidator(itemType, GetItemTypeValidator())
}

// NewItemGenericWithValidator constructs an empty ItemGeneric validated against
// the supplied ItemTypeValidator.
func NewItemGenericWithValidator(itemType string, validator *ItemTypeValidator) (*ItemGeneric, error) {
	if !validator.HasItemType(itemType) {
		return nil, errors.Errorf("invalid item type: %s", itemType)
	}
	return &ItemGeneric{
		ItemType:    itemType,
		ExtraFields: make(map[string]string),
	}, nil
}

// NewItemGenericWithData constructs an ItemGeneric of itemType and unmarshals
// JSON data into it using the default embedded schema validator.
func NewItemGenericWithData(itemType string, data []byte) (*ItemGeneric, error) {
	return NewItemGenericWithDataValidator(itemType, data, GetItemTypeValidator())
}

// NewItemGenericWithDataValidator constructs an ItemGeneric of itemType and
// unmarshals JSON data into it using the supplied ItemTypeValidator.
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

type genericFieldAccessor struct {
	get         func(*ItemGeneric) (string, bool)
	set         func(*ItemGeneric, string) error
	clear       func(*ItemGeneric)
	schemaField bool
}

func stringField(ref func(*ItemGeneric) *string, schemaField bool) genericFieldAccessor {
	return genericFieldAccessor{
		get: func(item *ItemGeneric) (string, bool) {
			value := *ref(item)
			return value, value != ""
		},
		set: func(item *ItemGeneric, value string) error {
			*ref(item) = value
			return nil
		},
		clear:       func(item *ItemGeneric) { *ref(item) = "" },
		schemaField: schemaField,
	}
}

func int64Field(ref func(*ItemGeneric) *int64, schemaField bool) genericFieldAccessor {
	return genericFieldAccessor{
		get: func(item *ItemGeneric) (string, bool) {
			value := *ref(item)
			return strconv.FormatInt(value, 10), value != 0
		},
		set: func(item *ItemGeneric, value string) error {
			parsed, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return errors.Wrapf(err, "invalid integer value %s", value)
			}
			*ref(item) = parsed
			return nil
		},
		clear:       func(item *ItemGeneric) { *ref(item) = 0 },
		schemaField: schemaField,
	}
}

func clearOnly(clear func(*ItemGeneric)) genericFieldAccessor {
	return genericFieldAccessor{clear: clear}
}

var genericFieldAccessors = map[string]genericFieldAccessor{
	"key":          stringField(func(i *ItemGeneric) *string { return &i.Key }, false),
	"version":      int64Field(func(i *ItemGeneric) *int64 { return &i.Version }, false),
	"itemType":     stringField(func(i *ItemGeneric) *string { return &i.ItemType }, false),
	"parentItem":   stringField(func(i *ItemGeneric) *string { return &i.ParentItem }, false),
	"dateAdded":    stringField(func(i *ItemGeneric) *string { return &i.DateAdded }, false),
	"dateModified": stringField(func(i *ItemGeneric) *string { return &i.DateModified }, false),

	"title":        stringField(func(i *ItemGeneric) *string { return &i.Title }, true),
	"abstractNote": stringField(func(i *ItemGeneric) *string { return &i.AbstractNote }, true),
	"date":         stringField(func(i *ItemGeneric) *string { return &i.Date }, true),
	"url":          stringField(func(i *ItemGeneric) *string { return &i.Url }, true),
	"extra":        stringField(func(i *ItemGeneric) *string { return &i.Extra }, true),
	"shortTitle":   stringField(func(i *ItemGeneric) *string { return &i.ShortTitle }, true),
	"linkMode":     stringField(func(i *ItemGeneric) *string { return &i.LinkMode }, true),
	"note":         stringField(func(i *ItemGeneric) *string { return &i.Note }, true),
	"contentType":  stringField(func(i *ItemGeneric) *string { return &i.ContentType }, true),
	"charset":      stringField(func(i *ItemGeneric) *string { return &i.Charset }, true),
	"filename":     stringField(func(i *ItemGeneric) *string { return &i.Filename }, true),
	"md5":          stringField(func(i *ItemGeneric) *string { return &i.MD5 }, true),
	"mtime":        int64Field(func(i *ItemGeneric) *int64 { return &i.MTime }, true),

	"tags":        clearOnly(func(i *ItemGeneric) { i.Tags = nil }),
	"creators":    clearOnly(func(i *ItemGeneric) { i.Creators = nil }),
	"collections": clearOnly(func(i *ItemGeneric) { i.Collections = nil }),
	"relations":   clearOnly(func(i *ItemGeneric) { i.Relations = nil }),
}

// MarshalJSON serializes both strongly typed fields and non-empty dynamic
// ExtraFields into a flat JSON object matching the Zotero API format.
func (item ItemGeneric) MarshalJSON() ([]byte, error) {
	type rawItem ItemGeneric

	if len(item.ExtraFields) == 0 {
		return json.Marshal(rawItem(item))
	}

	knownBytes, err := json.Marshal(rawItem(item))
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

// UnmarshalJSON populates known typed fields and stores all remaining non-empty
// JSON keys in ExtraFields.
func (item *ItemGeneric) UnmarshalJSON(data []byte) error {
	type rawItem ItemGeneric
	if err := json.Unmarshal(data, (*rawItem)(item)); err != nil {
		return err
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	for f := range genericFieldAccessors {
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

// Get returns a field value and whether the field is present.
func (item *ItemGeneric) Get(field string) (string, bool) {
	if accessor, ok := genericFieldAccessors[field]; ok {
		if accessor.get == nil {
			return "", false
		}
		return accessor.get(item)
	}
	val, ok := item.ExtraFields[field]
	return val, ok
}

// GetString returns the value of field as a string, or an empty string if absent.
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
	if accessor, ok := genericFieldAccessors[field]; ok && accessor.set != nil {
		if err := accessor.set(item, val); err != nil {
			return errors.Wrapf(err, "failed to set field %s", field)
		}
		return nil
	}
	if val == "" {
		delete(item.ExtraFields, field)
	} else {
		if item.ExtraFields == nil {
			item.ExtraFields = make(map[string]string)
		}
		item.ExtraFields[field] = val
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
	if accessor, ok := genericFieldAccessors[field]; ok {
		accessor.clear(item)
		return
	}
	if item.ExtraFields != nil {
		delete(item.ExtraFields, field)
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

	for name, accessor := range genericFieldAccessors {
		if !accessor.schemaField {
			continue
		}
		if _, present := accessor.get(item); present && !val.HasField(item.ItemType, name) {
			errs = append(errs, fmt.Errorf("field %q is not valid for itemType %q", name, item.ItemType))
		}
	}

	for f := range item.ExtraFields {
		if !val.HasField(item.ItemType, f) {
			errs = append(errs, fmt.Errorf("field %q is not valid for itemType %q", f, item.ItemType))
		}
	}

	return errors.Combine(errs...)
}
