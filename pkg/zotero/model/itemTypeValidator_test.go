package model_test

import (
	"testing"

	"github.com/je4/zsync/v2/pkg/zotero/model"
)

func TestNewItemTypeValidator(t *testing.T) {
	checker, err := model.NewItemTypeValidator()
	if err != nil {
		t.Fatalf("failed to create NewItemTypeValidator: %v", err)
	}
	if checker == nil {
		t.Fatal("expected non-nil ItemTypeValidator")
	}

	// Test HasField
	if !checker.HasField("book", "title") {
		t.Error("expected 'title' to be valid for book")
	}
	if !checker.HasField("book", "ISBN") {
		t.Error("expected 'ISBN' to be valid for book")
	}
	if checker.HasField("book", "nonExistentField") {
		t.Error("expected 'nonExistentField' to be invalid for book")
	}
	if checker.HasField("nonExistentType", "title") {
		t.Error("expected 'title' to be invalid for nonExistentType")
	}

	// Test HasCreatorType
	if !checker.HasCreatorType("book", "author") {
		t.Error("expected 'author' to be valid creatorType for book")
	}
	if !checker.HasCreatorType("book", "editor") {
		t.Error("expected 'editor' to be valid creatorType for book")
	}
	if checker.HasCreatorType("book", "programmer") {
		t.Error("expected 'programmer' to be invalid creatorType for book")
	}
	if !checker.HasCreatorType("artwork", "artist") {
		t.Error("expected 'artist' to be valid creatorType for artwork")
	}
	if checker.HasCreatorType("nonExistentType", "author") {
		t.Error("expected 'author' to be invalid for nonExistentType")
	}

	// Test GetFieldName
	expectedFieldNames := map[string]string{
		"abstractNote": "Abstract",
		"accessDate":   "Accessed",
		"callNumber":   "Call Number",
		"ISBN":         "ISBN",
		"DOI":          "DOI",
	}
	for key, expectedLabel := range expectedFieldNames {
		label, ok := checker.GetFieldName(key)
		if !ok {
			t.Errorf("expected field %q to exist in fieldNames", key)
		} else if label != expectedLabel {
			t.Errorf("for field %q, expected label %q, got %q", key, expectedLabel, label)
		}
	}

	if _, ok := checker.GetFieldName("nonExistentFieldKey"); ok {
		t.Error("expected nonExistentFieldKey to return false for GetFieldName")
	}

	// Test GetItemTypes
	itemTypes := checker.GetItemTypes()
	if len(itemTypes) == 0 {
		t.Fatal("expected non-empty itemTypes slice from GetItemTypes")
	}
	expectedItemTypes := []string{"book", "artwork", "journalArticle", "attachment", "note"}
	for _, it := range expectedItemTypes {
		if !checker.HasItemType(it) {
			t.Errorf("expected HasItemType(%q) to be true", it)
		}
	}

	// Test GetItemTypeName
	expectedItemTypeNames := map[string]string{
		"book":           "Book",
		"artwork":        "Artwork",
		"journalArticle": "Journal Article",
		"blogPost":       "Blog Post",
	}
	for key, expectedLabel := range expectedItemTypeNames {
		label, ok := checker.GetItemTypeName(key)
		if !ok {
			t.Errorf("expected itemType %q to exist in itemTypeNames", key)
		} else if label != expectedLabel {
			t.Errorf("for itemType %q, expected label %q, got %q", key, expectedLabel, label)
		}
	}
	if _, ok := checker.GetItemTypeName("nonExistentTypeKey"); ok {
		t.Error("expected nonExistentTypeKey to return false for GetItemTypeName")
	}
}

func TestItemTypeValidatorBaseFields(t *testing.T) {
	checker, err := model.NewItemTypeValidator()
	if err != nil {
		t.Fatalf("failed to create NewItemTypeValidator: %v", err)
	}

	// 1. Base Field Alias Resolution (GetBaseField)
	aliasTests := []struct {
		itemType      string
		field         string
		expectedBase  string
		expectedFound bool
	}{
		{"artwork", "artworkMedium", "medium", true},
		{"blogPost", "blogTitle", "publicationTitle", true},
		{"blogPost", "websiteType", "type", true},
		{"case", "caseName", "title", true},
		{"case", "docketNumber", "number", true},
		// Unaliased fields
		{"book", "title", "title", true},
		{"book", "ISBN", "ISBN", true},
		// Invalid field or type
		{"book", "invalidField", "", false},
		{"invalidType", "title", "", false},
	}

	for _, tt := range aliasTests {
		base, ok := checker.GetBaseField(tt.itemType, tt.field)
		if ok != tt.expectedFound {
			t.Errorf("GetBaseField(%q, %q) found = %v, expected %v", tt.itemType, tt.field, ok, tt.expectedFound)
		}
		if base != tt.expectedBase {
			t.Errorf("GetBaseField(%q, %q) = %q, expected %q", tt.itemType, tt.field, base, tt.expectedBase)
		}
	}

	// 2. Base to Specific Field Lookup (GetFieldByBase)
	baseLookupTests := []struct {
		itemType      string
		baseField     string
		expectedField string
		expectedFound bool
	}{
		{"artwork", "medium", "artworkMedium", true},
		{"blogPost", "publicationTitle", "blogTitle", true},
		{"blogPost", "type", "websiteType", true},
		{"case", "title", "caseName", true},
		{"case", "number", "docketNumber", true},
		{"blogPost", "title", "title", true},
		{"book", "publicationTitle", "", false},
		{"invalidType", "medium", "", false},
	}

	for _, tt := range baseLookupTests {
		field, ok := checker.GetFieldByBase(tt.itemType, tt.baseField)
		if ok != tt.expectedFound {
			t.Errorf("GetFieldByBase(%q, %q) found = %v, expected %v", tt.itemType, tt.baseField, ok, tt.expectedFound)
		}
		if field != tt.expectedField {
			t.Errorf("GetFieldByBase(%q, %q) = %q, expected %q", tt.itemType, tt.baseField, field, tt.expectedField)
		}
	}

	// 3. HasBaseField
	hasBaseTests := []struct {
		itemType      string
		baseField     string
		expectedFound bool
	}{
		{"artwork", "medium", true},
		{"artwork", "title", true},
		{"artwork", "publicationTitle", false},
		{"case", "title", true},
		{"invalidType", "medium", false},
	}

	for _, tt := range hasBaseTests {
		has := checker.HasBaseField(tt.itemType, tt.baseField)
		if has != tt.expectedFound {
			t.Errorf("HasBaseField(%q, %q) = %v, expected %v", tt.itemType, tt.baseField, has, tt.expectedFound)
		}
	}
}

func TestItemTypeValidatorFromData(t *testing.T) {
	customJSON := []byte(`{
		"itemTypes": [
			{
				"itemType": "customBook",
				"fields": [
					{"field": "zeta"},
					{"field": "alpha", "baseField": "standardAlpha"},
					{"field": "beta"}
				],
				"creatorTypes": [
					{"creatorType": "writer"},
					{"creatorType": "illustrator"}
				]
			}
		],
		"locales": {
			"en-US": {
				"fields": {
					"alpha": "Alpha Field",
					"beta": "Beta Field"
				},
				"itemTypes": {
					"customBook": "Custom Book"
				}
			}
		}
	}`)

	checker, err := model.NewItemTypeValidatorFromData(customJSON)
	if err != nil {
		t.Fatalf("unexpected error creating checker from custom data: %v", err)
	}

	customTypes := checker.GetItemTypes()
	if len(customTypes) != 1 || customTypes[0] != "customBook" {
		t.Errorf("expected GetItemTypes() to return ['customBook'], got %v", customTypes)
	}

	typeName, ok := checker.GetItemTypeName("customBook")
	if !ok || typeName != "Custom Book" {
		t.Errorf("expected GetItemTypeName('customBook') -> 'Custom Book', got %q (ok=%v)", typeName, ok)
	}

	if !checker.HasField("customBook", "alpha") {
		t.Error("expected 'alpha' to be present in customBook")
	}
	if !checker.HasField("customBook", "beta") {
		t.Error("expected 'beta' to be present in customBook")
	}
	if !checker.HasField("customBook", "zeta") {
		t.Error("expected 'zeta' to be present in customBook")
	}
	if checker.HasField("customBook", "gamma") {
		t.Error("expected 'gamma' to NOT be present in customBook")
	}

	// Test base field mappings on custom schema
	base, ok := checker.GetBaseField("customBook", "alpha")
	if !ok || base != "standardAlpha" {
		t.Errorf("expected GetBaseField('alpha') -> 'standardAlpha', got %q (ok=%v)", base, ok)
	}

	base, ok = checker.GetBaseField("customBook", "beta")
	if !ok || base != "beta" {
		t.Errorf("expected GetBaseField('beta') -> 'beta', got %q (ok=%v)", base, ok)
	}

	f, ok := checker.GetFieldByBase("customBook", "standardAlpha")
	if !ok || f != "alpha" {
		t.Errorf("expected GetFieldByBase('standardAlpha') -> 'alpha', got %q (ok=%v)", f, ok)
	}

	f, ok = checker.GetFieldByBase("customBook", "beta")
	if !ok || f != "beta" {
		t.Errorf("expected GetFieldByBase('beta') -> 'beta', got %q (ok=%v)", f, ok)
	}

	if !checker.HasBaseField("customBook", "standardAlpha") {
		t.Error("expected HasBaseField('customBook', 'standardAlpha') == true")
	}
	if !checker.HasBaseField("customBook", "beta") {
		t.Error("expected HasBaseField('customBook', 'beta') == true")
	}
	if checker.HasBaseField("customBook", "nonExistentBase") {
		t.Error("expected HasBaseField('customBook', 'nonExistentBase') == false")
	}

	if !checker.HasCreatorType("customBook", "writer") {
		t.Error("expected 'writer' creator type in customBook")
	}
	if !checker.HasCreatorType("customBook", "illustrator") {
		t.Error("expected 'illustrator' creator type in customBook")
	}
	if checker.HasCreatorType("customBook", "editor") {
		t.Error("expected 'editor' creator type to NOT be in customBook")
	}

	label, ok := checker.GetFieldName("alpha")
	if !ok || label != "Alpha Field" {
		t.Errorf("expected 'Alpha Field', got %q (ok=%v)", label, ok)
	}
}

func TestItemTypeValidatorGetItemTypeSchema(t *testing.T) {
	checker, err := model.NewItemTypeValidator()
	if err != nil {
		t.Fatalf("failed to create NewItemTypeValidator: %v", err)
	}

	if v := checker.GetSchemaVersion(); v <= 0 {
		t.Errorf("expected positive schema version, got %d", v)
	}

	fields, ok := checker.GetFields("artwork")
	if !ok || len(fields) == 0 {
		t.Fatalf("expected non-empty fields for artwork, got %v (ok=%v)", fields, ok)
	}
	creators, ok := checker.GetCreatorTypes("artwork")
	if !ok || len(creators) == 0 {
		t.Fatalf("expected non-empty creatorTypes for artwork, got %v (ok=%v)", creators, ok)
	}
	if _, ok := checker.GetFields("nonExistentType"); ok {
		t.Error("expected GetFields to return false for unknown itemType")
	}
	if _, ok := checker.GetCreatorTypes("nonExistentType"); ok {
		t.Error("expected GetCreatorTypes to return false for unknown itemType")
	}

	// Ensure returned slices are copies.
	fields[0] = "mutated"
	fieldsAgain, _ := checker.GetFields("artwork")
	if fieldsAgain[0] == "mutated" {
		t.Error("expected GetFields to return a cloned slice")
	}

	schema, ok := checker.GetItemTypeSchema("artwork")
	if !ok {
		t.Fatal("expected GetItemTypeSchema('artwork') to succeed")
	}
	if schema.ItemType != "artwork" || schema.Label != "Artwork" {
		t.Errorf("unexpected schema header: %+v", schema)
	}

	foundMediumAlias := false
	for _, f := range schema.Fields {
		if f.Field == "artworkMedium" {
			foundMediumAlias = true
			if f.BaseField != "medium" {
				t.Errorf("expected artworkMedium baseField 'medium', got %q", f.BaseField)
			}
		}
	}
	if !foundMediumAlias {
		t.Error("expected artworkMedium field in artwork schema")
	}

	foundPrimaryArtist := false
	for _, ct := range schema.CreatorTypes {
		if ct.CreatorType == "artist" {
			foundPrimaryArtist = true
			if !ct.Primary {
				t.Error("expected 'artist' creatorType to be marked primary for artwork")
			}
			if ct.Label != "Artist" {
				t.Errorf("expected 'artist' label 'Artist', got %q", ct.Label)
			}
		}
	}
	if !foundPrimaryArtist {
		t.Error("expected 'artist' creatorType in artwork schema")
	}

	if _, ok := checker.GetItemTypeSchema("nonExistentType"); ok {
		t.Error("expected GetItemTypeSchema to return false for unknown itemType")
	}
}
