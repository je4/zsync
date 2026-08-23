# `model`

The model package is the shared vocabulary between the Zotero API, PostgreSQL
storage, and the synchronizer.

## Object model

`Group` is the synchronization root. A group owns `Collection`, `Item`, and
`Tag` records. `Item` contains an `ItemGeneric` value because Zotero supports
many item types with different fields. Generated typed item structs and
accessors are derived from [`zotero_schema.json`](zotero_schema.json).

```mermaid
classDiagram
    Group "1" --> "many" Collection
    Group "1" --> "many" Item
    Group "1" --> "many" Tag
    Item --> ItemGeneric
    ItemGeneric --> ItemData
    ItemData <|.. ItemBook
    ItemData <|.. ItemAttachment
    ItemData <|.. ItemJournalArticle
```

## Invariants

- `Key` identifies an object within a library; `Version` is its remote change version.
- `new` and `modified` records are upload candidates.
- `SyncDirection` controls whether a group uploads, downloads, or does both.
- `ItemGeneric` preserves unknown fields while offering typed access to known fields.
- `Validate` checks item type, fields, and creator types against the embedded schema.
- `Relations`, `RelationList`, `ZoteroStringList`, and `ParentCollection` handle
  Zotero's inconsistent empty-value and scalar/list JSON forms.

## ItemTypeValidator & Schema Architecture

`ItemTypeValidator` provides fast in-memory validation and schema introspection for Zotero item types, valid fields, allowed creator roles, localized display labels, and bidirectional base field mapping.

### Architecture

```mermaid
graph TD
    JSON[zotero_schema.json] -->|loadSchema| IC[ItemTypeValidator]
    IC -->|itemType map| IT[itemType struct]
    IC -->|locales map| FN[fieldNames: map[string]string]
    
    IT --> TF[typeFields: fieldList sorted]
    IT --> CT[creatorType: fieldList sorted]
    IT --> BF[baseFields: field -> baseField]
    IT --> BTF[baseToField: baseField -> field]

    TF -->|Binary Search| HasField[HasField]
    CT -->|Binary Search| HasCreatorType[HasCreatorType]
    BF & TF -->|Alias Lookup| GetBaseField[GetBaseField]
    BTF & TF -->|Reverse Lookup| GetFieldByBase[GetFieldByBase / HasBaseField]
    FN -->|Map Lookup| GetFieldName[GetFieldName]
```

### Component Responsibilities & Indexing

- **`typeFields` (`fieldList`)**: Sorted list of valid fields for an item type, supporting logarithmic-time membership checks via binary search.
- **`creatorType` (`fieldList`)**: Sorted list of allowed creator roles (`author`, `artist`, `editor`, etc.) for an item type.
- **`baseFields` (`map[string]string`)**: Maps specialized, type-specific field names to their generic base field counterpart (e.g. `artworkMedium` &rarr; `medium`, `blogTitle` &rarr; `publicationTitle`, `caseName` &rarr; `title`).
- **`baseToField` (`map[string]string`)**: Inverse lookup mapping generic base field names back to the specialized field name for that item type (e.g. `medium` &rarr; `artworkMedium` for `artwork`).
- **`fieldNames` (`map[string]string`)**: Localized human-readable field labels extracted from `locales["en-US"].fields` (e.g. `abstractNote` &rarr; `"Abstract"`, `accessDate` &rarr; `"Accessed"`).

### Bidirectional Base Field Translation

Zotero defines abstract base fields that represent semantic concepts across different media types:
- `publicationTitle` is specialized as `blogTitle` on `blogPost`, `bookTitle` on `bookSection`, `dictionaryTitle` on `dictionaryEntry`, and `encyclopediaTitle` on `encyclopediaArticle`.
- `medium` is specialized as `artworkMedium` on `artwork`, `audioRecordingFormat` on `audioRecording`, and `interviewMedium` on `interview`.
- `title` is specialized as `caseName` on `case` and `nameOfAct` on `statute`.

`ItemTypeValidator` exposes methods to navigate these relationships:
1. `GetBaseField(itemTypeName, field string) (string, bool)`:
   - Returns the base field alias if one is defined (e.g., `GetBaseField("artwork", "artworkMedium")` &rarr; `("medium", true)`).
   - Returns the field name itself if valid but unaliased (e.g., `GetBaseField("book", "title")` &rarr; `("title", true)`).
   - Returns `("", false)` if the field is invalid for the type or the type is unknown.
2. `GetFieldByBase(itemTypeName, baseField string) (string, bool)`:
   - Returns the specialized field if aliased (e.g., `GetFieldByBase("blogPost", "publicationTitle")` &rarr; `("blogTitle", true)`).
   - Returns the base field directly if supported as a regular field (e.g., `GetFieldByBase("blogPost", "title")` &rarr; `("title", true)`).
   - Returns `("", false)` if the base field is not supported on that item type.
3. `HasBaseField(itemTypeName, baseField string) bool`:
   - Checks whether the item type supports the given base field (directly or via specialization).

### Usage Examples

```go
package main

import (
    "fmt"
    "log"

    "github.com/je4/zsync/v2/pkg/zotero/model"
)

func main() {
    // 1. Initialize ItemTypeValidator with embedded schema
    checker, err := model.NewItemTypeValidator()
    if err != nil {
        log.Fatalf("failed to initialize item type validator: %v", err)
    }

    // 2. Validate fields and creator types
    if checker.HasField("book", "ISBN") {
        fmt.Println("book supports ISBN")
    }
    if checker.HasCreatorType("artwork", "artist") {
        fmt.Println("artwork supports artist creator type")
    }

    // 3. Resolve base fields
    if base, ok := checker.GetBaseField("artwork", "artworkMedium"); ok {
        fmt.Printf("artwork.artworkMedium base field: %s\n", base) // "medium"
    }

    // 4. Reverse lookup from base field
    if field, ok := checker.GetFieldByBase("blogPost", "publicationTitle"); ok {
        fmt.Printf("blogPost field for publicationTitle: %s\n", field) // "blogTitle"
    }

    // 5. Query localized en-US label
    if label, ok := checker.GetFieldName("abstractNote"); ok {
        fmt.Printf("Label for abstractNote: %s\n", label) // "Abstract"
    }
}
```

Run `go generate ./pkg/zotero/model` after changing the schema. Generated files
are `item_types_gen.go` and `item_accessors_gen.go`.
