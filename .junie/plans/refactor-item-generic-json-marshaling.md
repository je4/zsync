---
sessionId: session-260824-083650-1hw5
---

# Requirements

### Overview & Goals
The goal is to simplify `ItemGeneric` JSON serialization in `pkg/zotero/model/itemGeneric.go` by removing the redundant `itemGenericKnown` helper struct and eliminating manual field-by-field copying.

### Scope
- **In Scope:**
  - Removing the `itemGenericKnown` struct definition in `pkg/zotero/model/itemGeneric.go`.
  - Updating `MarshalJSON` and `UnmarshalJSON` to use Go's standard type definition shadowing (`type rawItem ItemGeneric`).
  - Verifying serialization behavior against existing unit tests in `pkg/zotero/model/model_test.go`.
- **Out of Scope:**
  - Changes to the public API of `ItemGeneric` or its field structures.
  - Changes to schema validation or other model types.

### Functional Requirements
- `ItemGeneric.MarshalJSON` must continue to correctly serialize core fields, attachment fields, embedded `ItemDataBase`, and dynamic `ExtraFields`.
- `ItemGeneric.UnmarshalJSON` must correctly populate core fields, attachment fields, and embedded `ItemDataBase`, while parsing unmapped fields into `ExtraFields`.
- Custom JSON serialization must avoid recursion / stack overflow without requiring a duplicated struct definition.

# Technical Design

### Current Implementation
`pkg/zotero/model/itemGeneric.go` defines `itemGenericKnown` as a duplicate of `ItemGeneric` (minus `ExtraFields`) to prevent recursive calls to `MarshalJSON`/`UnmarshalJSON`. In `UnmarshalJSON`, fields are deserialized into `itemGenericKnown` and then manually assigned to `ItemGeneric` line by line across ~14 statements.

### Key Decisions
- **Use Local Type Shadowing (`type rawItem ItemGeneric`)**:
  - *Approach:* Declare `type rawItem ItemGeneric` inside `MarshalJSON` and `UnmarshalJSON`.
  - *Rationale:* In Go, a new type definition inherits struct fields and memory layout but does not inherit the method set (`MarshalJSON`/`UnmarshalJSON`), preventing recursion while enabling in-place unmarshaling via pointer conversion `(*rawItem)(item)`.

### Proposed Changes
In `pkg/zotero/model/itemGeneric.go`:
1. Remove `type itemGenericKnown struct`.
2. In `MarshalJSON`: replace `known := itemGenericKnown{...}` with `rawItem(item)`.
3. In `UnmarshalJSON`: replace `var known itemGenericKnown` with `json.Unmarshal(data, (*rawItem)(item))` and delete all manual field assignment statements.

### File Structure
- `pkg/zotero/model/itemGeneric.go`: Updated implementation of `MarshalJSON` and `UnmarshalJSON`.

# Testing

### Validation Approach
Verify behavior using the existing comprehensive test suite in `pkg/zotero/model/model_test.go`.

### Key Scenarios
- **Core and Attachment Fields**: Deserializing and serializing standard fields (e.g. `title`, `abstractNote`, `linkMode`, `mtime`).
- **Dynamic Extra Fields**: Items containing fields not in `knownGenericFields` are correctly partitioned into `ExtraFields` and serialized back.
- **Empty Extra Fields**: Items with no dynamic fields serialize directly without extra map allocations.
- **Version & Key Handling**: Ensure `omitzero` / `omitempty` rules operate consistently with `ItemDataBase`.

# Delivery Steps

### ✓ Step 1: Refactor MarshalJSON and UnmarshalJSON in ItemGeneric
`ItemGeneric` JSON methods use type shadowing instead of a separate helper struct.

- Define a local type `type rawItem ItemGeneric` in `MarshalJSON` and marshal `rawItem(item)`.
- Define a local type `type rawItem ItemGeneric` in `UnmarshalJSON` and unmarshal directly into `(*rawItem)(item)`.
- Remove manual copying of 14 fields (`item.Title = known.Title`, etc.) in `UnmarshalJSON`.
- Remove `itemGenericKnown` struct definition from `pkg/zotero/model/itemGeneric.go`.

### ✓ Step 2: Validate JSON serialization with model test suite
All unit tests in `pkg/zotero/model` pass without regressions.

- Run `model_test.go` test cases covering `ItemGeneric` serialization (`TestItemGenericJSONRoundtripDynamicFields`, `TestItemGenericVersionSerialization`, etc.).
- Validate roundtrip behavior for items with core fields, attachment fields, and dynamic schema `ExtraFields`.