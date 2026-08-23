---
sessionId: session-260823-113034-17rf
---

# Requirements

### Overview & Goals
1. Extend `ItemChecker` in `pkg/zotero/model/itemChecker.go` to parse, store, and query `baseField` mappings from `zotero_schema.json`.
2. Expand the `pkg/zotero/model/README.md` documentation to thoroughly describe `ItemChecker`, its internal data structures, lookup algorithms, `baseField` bidirectional mapping, localized label resolution, and usage patterns.

### Scope
- **In Scope:**
  - **ItemChecker BaseField Support**:
    - Update `rawItemTypeSchema` to unmarshal `baseField` for each field definition.
    - Update internal `itemType` struct to store `baseFields map[string]string` (field -> baseField) and `baseToField map[string]string` (baseField -> field).
    - Implement public query methods on `*ItemChecker`:
      - `GetBaseField(itemTypeName, field string) (string, bool)`
      - `GetFieldByBase(itemTypeName, baseField string) (string, bool)`
      - `HasBaseField(itemTypeName, baseField string) bool`
  - **Testing**:
    - Unit tests in `pkg/zotero/model/itemChecker_test.go` for base field resolution, inverse lookups, existence checks, unaliased fields, and edge cases.
    - Internal tests in `pkg/zotero/model/itemChecker_internal_test.go` verifying map initialization and sorted invariant guarantees.
  - **Documentation**:
    - Update `pkg/zotero/model/README.md` with a dedicated section on `ItemChecker`, its architecture diagram, component responsibilities, `baseField` semantics, and example code snippets.
- **Out of Scope:**
  - Modifying `zotero_schema.json`.
  - Changing code generation in `pkg/zotero/model/generator/main.go` or the legacy `Schema` struct in `schema.go`.

### Functional Requirements
- **FR-1**: `loadSchema` must unmarshal `baseField` from the `fields` array within `itemTypes`.
- **FR-2**: For each item type, populate:
  - `baseFields`: maps specialized field names to their base field (e.g., `"artworkMedium"` -> `"medium"`, `"blogTitle"` -> `"publicationTitle"`).
  - `baseToField`: maps base fields to the specialized field name for that type (e.g., `"medium"` -> `"artworkMedium"`, `"publicationTitle"` -> `"blogTitle"`).
- **FR-3**: `GetBaseField(itemTypeName, field string) (string, bool)`:
  - Returns `(baseField, true)` if the field has an explicit base field mapping on that item type.
  - Returns `(field, true)` if the field is valid on that item type without an explicit `baseField` mapping (i.e. it is its own base field like `"title"`).
  - Returns `("", false)` if the field is not valid for that item type or item type is unknown.
- **FR-4**: `GetFieldByBase(itemTypeName, baseField string) (string, bool)`:
  - Returns `(field, true)` if the item type maps `baseField` to a specialized field (e.g., `"publicationTitle"` -> `"blogTitle"` on `"blogPost"`).
  - Returns `(baseField, true)` if `baseField` is directly present as a valid field on that item type (e.g., `"title"` on `"blogPost"`).
  - Returns `("", false)` if the base field is not supported on that item type.
- **FR-5**: `HasBaseField(itemTypeName, baseField string) bool` returns `true` if `GetFieldByBase` finds a matching field for the item type.
- **FR-6**: `pkg/zotero/model/README.md` must document `ItemChecker` design, architecture diagram, base field mappings, query methods, and code examples.

# Technical Design

### Current Implementation
`pkg/zotero/model/itemChecker.go` currently defines:
```go
type fieldList []string

type itemType struct {
	typeFields  fieldList
	creatorType fieldList
}

type ItemChecker struct {
	fieldNames map[string]string
	itemType   map[string]itemType
}
```

### Proposed Changes

#### 1. Schema Unmarshaling and Internal Storage
Update `rawItemTypeSchema` and `itemType` in `pkg/zotero/model/itemChecker.go`:
```go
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

type itemType struct {
	typeFields  fieldList
	creatorType fieldList
	baseFields  map[string]string // specialized field -> baseField
	baseToField map[string]string // baseField -> specialized field
}
```

#### 2. Population in `loadSchema`
In `(it *ItemChecker) loadSchema(data []byte) error`:
- Allocate `baseFields` and `baseToField` maps per `itemType`.
- When iterating `rawType.Fields`:
  - Append `f.Field` to `fields`.
  - If `f.BaseField != ""`:
    - `baseFields[f.Field] = f.BaseField`
    - `baseToField[f.BaseField] = f.Field`
- Sort `fields` and `creators` via `slices.Sort()`.

#### 3. BaseField Query Methods on `*ItemChecker`
- `GetBaseField(itemTypeName, field string) (string, bool)`:
  - If `!it.HasField(itemTypeName, field)` -> returns `"", false`.
  - If `base, ok := it.itemType[itemTypeName].baseFields[field]` -> returns `base, true`.
  - Otherwise returns `field, true` (the field itself is the base field).
- `GetFieldByBase(itemTypeName, baseField string) (string, bool)`:
  - Looks up `entry, ok := it.itemType[itemTypeName]`.
  - If `f, ok := entry.baseToField[baseField]` -> returns `f, true`.
  - If `slices.Contains(entry.typeFields, baseField)` -> returns `baseField, true`.
  - Otherwise returns `"", false`.
- `HasBaseField(itemTypeName, baseField string) bool`:
  - `_, ok := it.GetFieldByBase(itemTypeName, baseField)`
  - Returns `ok`.

#### 4. Documentation Extension in `pkg/zotero/model/README.md`
Add a dedicated `## ItemChecker & Schema Architecture` section with:
- Purpose: Fast in-memory validation of item types, valid fields, creator roles, and localized field names.
- Bidirectional Base Field Translation: Explanation of generic base fields (e.g., `publicationTitle`, `medium`, `title`) vs item-specific aliases (e.g., `blogTitle`, `artworkMedium`, `caseName`).
- Architecture Diagram in Mermaid showing JSON loading, indexed representations (`typeFields`, `creatorType`, `baseFields`, `baseToField`, `fieldNames`), and query API.
- Code usage examples for `NewItemChecker()`, `HasField()`, `HasCreatorType()`, `GetBaseField()`, `GetFieldByBase()`, and `GetFieldName()`.

### Architecture Diagram
```mermaid
graph TD
    JSON[zotero_schema.json] -->|loadSchema| IC[ItemChecker]
    IC -->|itemType map| IT[itemType struct]
    IC -->|locales map| FN[fieldNames: map[string]string]
    
    IT --> TF[typeFields: fieldList (sorted)]
    IT --> CT[creatorType: fieldList (sorted)]
    IT --> BF[baseFields: field -> baseField]
    IT --> BTF[baseToField: baseField -> field]

    TF -->|Lookup| HasField[HasField]
    CT -->|Lookup| HasCreatorType[HasCreatorType]
    BF & TF -->|Lookup| GetBaseField[GetBaseField]
    BTF & TF -->|Lookup| GetFieldByBase[GetFieldByBase / HasBaseField]
    FN -->|Lookup| GetFieldName[GetFieldName]
```

### File Structure
- `pkg/zotero/model/itemChecker.go`: Extend `rawItemTypeSchema`, `itemType`, `loadSchema`, and add baseField methods.
- `pkg/zotero/model/itemChecker_test.go`: Unit tests for `GetBaseField`, `GetFieldByBase`, `HasBaseField`, and custom fixtures.
- `pkg/zotero/model/itemChecker_internal_test.go`: Internal validation for map contents and sort invariants.
- `pkg/zotero/model/README.md`: Extended documentation with architecture diagram, base field explanation, and usage examples.

# Testing

### Validation Approach
Run unit tests in `pkg/zotero/model/` against embedded schema and synthetic test payloads using `go test ./pkg/zotero/model/...`.

### Key Scenarios
1. **Base Field Alias Resolution (`GetBaseField`)**:
   - `GetBaseField("artwork", "artworkMedium")` -> `("medium", true)`
   - `GetBaseField("blogPost", "blogTitle")` -> `("publicationTitle", true)`
   - `GetBaseField("blogPost", "websiteType")` -> `("type", true)`
   - `GetBaseField("case", "caseName")` -> `("title", true)`
   - `GetBaseField("case", "docketNumber")` -> `("number", true)`
2. **Unaliased / Standard Field Resolution (`GetBaseField`)**:
   - `GetBaseField("book", "title")` -> `("title", true)`
   - `GetBaseField("book", "ISBN")` -> `("ISBN", true)`
   - `GetBaseField("book", "invalidField")` -> `("", false)`
   - `GetBaseField("invalidType", "title")` -> `("", false)`
3. **Base to Specific Field Lookup (`GetFieldByBase`)**:
   - `GetFieldByBase("artwork", "medium")` -> `("artworkMedium", true)`
   - `GetFieldByBase("blogPost", "publicationTitle")` -> `("blogTitle", true)`
   - `GetFieldByBase("blogPost", "title")` -> `("title", true)`
   - `GetFieldByBase("book", "publicationTitle")` -> `("", false)`
4. **HasBaseField Verification**:
   - `HasBaseField("artwork", "medium")` -> `true`
   - `HasBaseField("artwork", "title")` -> `true`
   - `HasBaseField("artwork", "publicationTitle")` -> `false`
5. **Custom Data Fixture**:
   - Verify unmarshaling with custom schema containing custom `baseField` definitions.
6. **Documentation Accuracy**:
   - Ensure markdown renders cleanly and code examples match the actual Go signatures.

# Delivery Steps

### ✓ Step 1: Implement baseField support and query methods in ItemChecker
Extend `ItemChecker` in `pkg/zotero/model/itemChecker.go` to parse `baseField` metadata from `zotero_schema.json` and provide bidirectional lookup methods.

- Update `rawItemTypeSchema` to unmarshal `BaseField string` from the `fields` array.
- Update `itemType` struct to include `baseFields map[string]string` and `baseToField map[string]string`.
- Update `loadSchema` to populate both maps during schema unmarshaling.
- Implement `GetBaseField(itemTypeName, field string) (string, bool)`.
- Implement `GetFieldByBase(itemTypeName, baseField string) (string, bool)`.
- Implement `HasBaseField(itemTypeName, baseField string) bool`.

### ✓ Step 2: Add comprehensive unit tests for baseField mapping and validation
Expand test coverage in `pkg/zotero/model/itemChecker_test.go` and `pkg/zotero/model/itemChecker_internal_test.go` for base fields and schema invariants.

- Add test cases verifying base field resolution for known aliases (`artworkMedium` -> `medium`, `blogTitle` -> `publicationTitle`, `caseName` -> `title`).
- Add test cases verifying base-to-field reverse lookups (`medium` -> `artworkMedium`, `publicationTitle` -> `blogTitle`).
- Add test cases verifying standard unaliased fields (`title`, `ISBN`) and unknown fields/types.
- Add test cases for `HasBaseField`.
- Add test cases with custom JSON schemas defining custom base fields.
- Update internal tests to verify `baseFields` and `baseToField` map integrity across all parsed item types.

### ✓ Step 3: Extend model package documentation with ItemChecker architecture and usage
Update `pkg/zotero/model/README.md` to document the `ItemChecker` component, architecture, and developer usage patterns.

- Add a new section `## ItemChecker & Schema Architecture` to `pkg/zotero/model/README.md`.
- Include a Mermaid architecture diagram showing JSON schema parsing into indexed structures (`typeFields`, `creatorType`, `baseFields`, `baseToField`, `fieldNames`).
- Document the bidirectional `baseField` normalization mechanism with concrete examples.
- Provide clear Go code examples demonstrating `NewItemChecker()`, `HasField()`, `HasCreatorType()`, `GetBaseField()`, `GetFieldByBase()`, and `GetFieldName()`.