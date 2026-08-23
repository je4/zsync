package model

import (
	"slices"
	"testing"
)

func TestItemTypeValidatorInternalSorting(t *testing.T) {
	checker, err := NewItemTypeValidator()
	if err != nil {
		t.Fatalf("failed to create NewItemTypeValidator: %v", err)
	}

	if len(checker.itemType) == 0 {
		t.Fatal("expected non-empty itemType map")
	}

	for typeName, it := range checker.itemType {
		if !slices.IsSorted(it.itemTypes) {
			t.Errorf("itemType %q itemTypes is not sorted: %v", typeName, it.itemTypes)
		}
		if len(it.itemTypes) != len(checker.itemType) {
			t.Errorf("itemType %q itemTypes length %d does not match total itemTypes %d", typeName, len(it.itemTypes), len(checker.itemType))
		}
		if !slices.IsSorted(it.typeFields) {
			t.Errorf("itemType %q typeFields is not sorted: %v", typeName, it.typeFields)
		}
		if !slices.IsSorted(it.creatorType) {
			t.Errorf("itemType %q creatorType is not sorted: %v", typeName, it.creatorType)
		}

		// Verify baseFields and baseToField bidirectional integrity
		for field, base := range it.baseFields {
			if !slices.Contains(it.typeFields, field) {
				t.Errorf("itemType %q baseField key %q is not in typeFields", typeName, field)
			}
			mappedField, ok := it.baseToField[base]
			if !ok {
				t.Errorf("itemType %q baseToField missing mapping for base %q", typeName, base)
			} else if mappedField != field {
				t.Errorf("itemType %q baseToField[%q] = %q, expected %q", typeName, base, mappedField, field)
			}
		}

		for base, field := range it.baseToField {
			mappedBase, ok := it.baseFields[field]
			if !ok {
				t.Errorf("itemType %q baseFields missing mapping for field %q", typeName, field)
			} else if mappedBase != base {
				t.Errorf("itemType %q baseFields[%q] = %q, expected %q", typeName, field, mappedBase, base)
			}
		}
	}
}
