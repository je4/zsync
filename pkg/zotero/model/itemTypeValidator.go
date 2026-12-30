package model

import (
	_ "embed"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"
	"sync"
)

//go:embed zotero_schema.json
var schemaJSON []byte

var (
	defaultItemTypeValidator     *ItemTypeValidator
	defaultItemTypeValidatorOnce sync.Once
	defaultItemTypeValidatorErr  error
)

// GetValidator returns the parsed singleton Zotero Validator.
func GetItemTypeValidator() *ItemTypeValidator {
	defaultItemTypeValidatorOnce.Do(func() {
		defaultItemTypeValidator, defaultItemTypeValidatorErr = NewItemTypeValidator()
	})
	if defaultItemTypeValidatorErr != nil {
		panic(fmt.Sprintf("failed to parse embedded zotero Validator: %v", defaultItemTypeValidatorErr))
	}
	return defaultItemTypeValidator
}

type fieldList []string

type itemType struct {
	itemTypes   fieldList
	typeFields  fieldList
	creatorType fieldList
	baseFields  map[string]string
	baseToField map[string]string
}

// ItemTypeValidator provides schema-backed validation and lookup for Zotero
// item types, allowed fields, creator roles, base-field aliases, and en-US
// display labels loaded from zotero_schema.json.
type ItemTypeValidator struct {
	itemTypeNames map[string]string
	fieldNames    map[string]string
	itemType      map[string]itemType
}

type rawItemTypeSchema struct {
	ItemType string `json:"itemType"`
	Fields   []struct {
		Field     string `json:"field"`
		BaseField string `json:"baseField,omitempty"`
	} `json:"fields"`
	CreatorTypes []struct {
		CreatorType string `json:"creatorType"`
	} `json:"creatorTypes"`
}

type rawSchema struct {
	ItemTypes []rawItemTypeSchema `json:"itemTypes"`
	Locales   map[string]struct {
		Fields    map[string]string `json:"fields"`
		ItemTypes map[string]string `json:"itemTypes"`
	} `json:"locales"`
}

func (it *ItemTypeValidator) loadSchema(data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("empty schema data")
	}

	var raw rawSchema
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("failed to parse schema json: %w", err)
	}

	allItemTypes := make(fieldList, 0, len(raw.ItemTypes))
	for _, rawType := range raw.ItemTypes {
		allItemTypes = append(allItemTypes, rawType.ItemType)
	}
	slices.Sort(allItemTypes)

	it.itemType = make(map[string]itemType, len(raw.ItemTypes))
	for _, rawType := range raw.ItemTypes {
		fields := make(fieldList, 0, len(rawType.Fields))
		baseFields := make(map[string]string)
		baseToField := make(map[string]string)
		for _, f := range rawType.Fields {
			fields = append(fields, f.Field)
			if f.BaseField != "" {
				baseFields[f.Field] = f.BaseField
				baseToField[f.BaseField] = f.Field
			}
		}
		if rawType.ItemType == "note" {
			if !slices.Contains(fields, "note") {
				fields = append(fields, "note")
			}
		}
		if rawType.ItemType == "attachment" {
			for _, af := range []string{"linkMode", "note", "contentType", "charset", "filename", "md5", "mtime"} {
				if !slices.Contains(fields, af) {
					fields = append(fields, af)
				}
			}
		}
		slices.Sort(fields)

		creators := make(fieldList, 0, len(rawType.CreatorTypes))
		for _, ct := range rawType.CreatorTypes {
			creators = append(creators, ct.CreatorType)
		}
		slices.Sort(creators)

		it.itemType[rawType.ItemType] = itemType{
			itemTypes:   allItemTypes,
			typeFields:  fields,
			creatorType: creators,
			baseFields:  baseFields,
			baseToField: baseToField,
		}
	}

	it.fieldNames = make(map[string]string)
	it.itemTypeNames = make(map[string]string)
	if enUS, ok := raw.Locales["en-US"]; ok {
		if enUS.Fields != nil {
			maps.Copy(it.fieldNames, enUS.Fields)
		}
		if enUS.ItemTypes != nil {
			maps.Copy(it.itemTypeNames, enUS.ItemTypes)
		}
	}

	return nil
}

// NewItemTypeValidator creates an ItemTypeValidator initialized with the embedded schema.
func NewItemTypeValidator() (*ItemTypeValidator, error) {
	return NewItemTypeValidatorFromData(schemaJSON)
}

// NewItemTypeValidatorFromData creates an ItemTypeValidator initialized with the provided schema data.
func NewItemTypeValidatorFromData(data []byte) (*ItemTypeValidator, error) {
	it := &ItemTypeValidator{}
	if err := it.loadSchema(data); err != nil {
		return nil, err
	}
	return it, nil
}

// HasItemType returns true if itemTypeName is recognized by the validator.
func (it *ItemTypeValidator) HasItemType(itemTypeName string) bool {
	if it == nil || it.itemType == nil {
		return false
	}
	_, ok := it.itemType[itemTypeName]
	return ok
}

// HasField returns true if field is valid for itemTypeName.
func (it *ItemTypeValidator) HasField(itemTypeName, field string) bool {
	if it == nil || it.itemType == nil {
		return false
	}
	entry, ok := it.itemType[itemTypeName]
	if !ok {
		return false
	}
	return slices.Contains(entry.typeFields, field)
}

// HasCreatorType returns true if creatorType is valid for itemTypeName.
func (it *ItemTypeValidator) HasCreatorType(itemTypeName, creatorType string) bool {
	if it == nil || it.itemType == nil {
		return false
	}
	entry, ok := it.itemType[itemTypeName]
	if !ok {
		return false
	}
	return slices.Contains(entry.creatorType, creatorType)
}

// GetBaseField returns the base field for the given field in itemTypeName.
// If the field is valid and has an explicit baseField alias, it returns (baseField, true).
// If the field is valid without an alias, it returns (field, true).
// If the field is invalid or itemTypeName is unknown, it returns ("", false).
func (it *ItemTypeValidator) GetBaseField(itemTypeName, field string) (string, bool) {
	if it == nil || it.itemType == nil {
		return "", false
	}
	entry, ok := it.itemType[itemTypeName]
	if !ok {
		return "", false
	}
	if !slices.Contains(entry.typeFields, field) {
		return "", false
	}
	if base, ok := entry.baseFields[field]; ok {
		return base, true
	}
	return field, true
}

// GetFieldByBase returns the item-specific field for a given baseField in itemTypeName.
// If the item type maps the baseField to a specialized field, it returns (field, true).
// If the baseField itself is directly a valid field on itemTypeName, it returns (baseField, true).
// If the baseField is not supported for itemTypeName, it returns ("", false).
func (it *ItemTypeValidator) GetFieldByBase(itemTypeName, baseField string) (string, bool) {
	if it == nil || it.itemType == nil {
		return "", false
	}
	entry, ok := it.itemType[itemTypeName]
	if !ok {
		return "", false
	}
	if f, ok := entry.baseToField[baseField]; ok {
		return f, true
	}
	if slices.Contains(entry.typeFields, baseField) {
		return baseField, true
	}
	return "", false
}

// HasBaseField reports whether the given baseField is supported (directly or via alias) on itemTypeName.
func (it *ItemTypeValidator) HasBaseField(itemTypeName, baseField string) bool {
	_, ok := it.GetFieldByBase(itemTypeName, baseField)
	return ok
}

// GetItemType returns the itemType struct for itemTypeName if it exists.
func (it *ItemTypeValidator) getItemType(itemTypeName string) (itemType, bool) {
	if it == nil || it.itemType == nil {
		return itemType{}, false
	}
	entry, ok := it.itemType[itemTypeName]
	return entry, ok
}

// GetItemTypes returns a sorted slice of all allowed item types.
func (it *ItemTypeValidator) GetItemTypes() []string {
	keys := slices.Collect(maps.Keys(it.itemType))
	slices.Sort(keys)
	return keys
}

// GetFieldName returns the en-US localized label for field.
func (it *ItemTypeValidator) GetFieldName(field string) (string, bool) {
	if it == nil || it.fieldNames == nil {
		return "", false
	}
	name, ok := it.fieldNames[field]
	return name, ok
}

// GetItemTypeName returns the en-US localized label for itemTypeName.
func (it *ItemTypeValidator) GetItemTypeName(itemTypeName string) (string, bool) {
	if it == nil || it.itemTypeNames == nil {
		return "", false
	}
	name, ok := it.itemTypeNames[itemTypeName]
	return name, ok
}
