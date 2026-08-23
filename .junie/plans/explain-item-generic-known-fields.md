---
sessionId: session-260823-110410-1hzl
---

# Requirements

### Overview & Goals
The user inquired whether there are fields that occur across all Zotero item types in `zotero_schema.json`, how `itemGenericKnown` in `pkg/zotero/model/itemGeneric.go` relates to them, what the meaning and role of `baseField` is in `zotero_schema.json`, and whether all schema fields (apart from creators) are string fields.

### Scope
- **In Scope:** Detailed analysis of `zotero_schema.json` item types, `fields` arrays, field data types, `baseField` semantics, `itemGenericKnown`, and `ItemDataBase` base API metadata.
- **Out of Scope:** Structural modifications to the Zotero JSON schema unless explicitly requested.

### Findings
1. **Schema Fields Intersection is Empty:** In `zotero_schema.json`, there is **no field** present in all `itemTypes`. Types such as `annotation` and `note` have empty `fields: []` definitions.
2. **All Schema Fields are Strings:** All bibliographic and content fields defined under `fields` in `zotero_schema.json` are of type `string` (including numbers and dates such as `pages`, `volume`, `date`, `runningTime`, `ISBN`).
3. **Non-String Exceptions:**
   - `mtime` in `attachment` is an integer (`int64`).
   - Base metadata in `ItemDataBase` includes `version` (`int64`), `tags` (`[]ItemTag`), `relations` (`map[string][]string`), `collections` (`[]string`), and `creators` (`[]ItemDataPerson`).
4. **Bibliographic Discrepancies & Base Fields:** Many item types use domain-specific field names that map to a common `baseField` (e.g. `caseName` has `baseField: "title"`, `dateDecided` has `baseField: "date"`, `court` has `baseField: "authority"`).
5. **Role of `baseField`:** 
   - **Semantic Equivalence:** Defines underlying generic fields (e.g. `publicationTitle`, `title`, `publisher`, `date`, `pages`, `volume`, `authority`, `number`).
   - **Type Conversion / Morphing:** Enables seamless field data transfer when switching item types in Zotero.
   - **Citation Mapping (CSL):** Enables CSL variables to map to standardized base variables regardless of specific item type field naming.
   - **Search & Filtering:** Facilitates unified querying across fields sharing the same underlying base field.
6. **API Base Metadata:** Top-level metadata defined in `ItemDataBase` (`key`, `version`, `itemType`, `tags`, `relations`, `dateAdded`, `dateModified`, `parentItem`, `collections`) are universal API envelope properties present across all items.
7. **`itemGenericKnown` Purpose:** `itemGenericKnown` combines `ItemDataBase` with the union of the most common bibliographic fields and attachment-specific fields for efficient JSON parsing.

# Technical Design

### Current Implementation
- `pkg/zotero/model/itemGeneric.go`:
  - `ItemGeneric` and `itemGenericKnown` hold fixed struct fields for fast unmarshaling/marshaling of frequently accessed fields.
  - `ExtraFields map[string]string` captures any type-specific fields not explicitly modeled in `itemGenericKnown`.
  - `Validate()` validates field presence against `GetSchema().IsValidField(itemType, field)`.

- `pkg/zotero/model/item.go`:
  - `ItemDataBase` provides common top-level metadata properties.

- `pkg/zotero/model/schema.go`:
  - Enforces schema rules defined in `zotero_schema.json`.

### Key Field Categories in `itemGenericKnown` vs `zotero_schema.json`
| Category | Fields | Occurrence across ItemTypes |
| :--- | :--- | :--- |
| **ItemDataBase (API Base)** | `key`, `version`, `itemType`, `tags`, `relations`, `dateAdded`, `dateModified`, `parentItem`, `collections` | Universal across all Zotero items (API envelope) |
| **Creators** | `creators` | Most bibliographic types; invalid on `note`, `attachment`, `annotation` |
| **Core Fields** | `title`, `abstractNote`, `date`, `url`, `extra`, `shortTitle` | Common bibliographic types; absent in `note`, `annotation` |
| **Attachment / Note Fields** | `linkMode`, `contentType`, `charset`, `filename`, `md5`, `mtime`, `note` | Restricted to `attachment` and/or `note` |
| **Schema Field Intersection** | *None* ($\emptyset$) | In `zotero_schema.json`, `annotation` and `note` have `fields: []` |

# Delivery Steps

###   Step 1: Analyze field distribution across Zotero item types
Analyse and document the field overlap between `itemGenericKnown` and the Zotero schema definitions across all supported item types.

- Inspect `zotero_schema.json` and `schema.go` to identify which fields belong to universal metadata vs. item-specific sets.
- Verify that serialization and deserialization in `pkg/zotero/model/itemGeneric.go` correctly map known vs. extra fields for all item types.

###   Step 2: Document and verify itemGeneric field handling
Document the field categorization in `pkg/zotero/model/itemGeneric.go` or add comments/tests verifying field handling across various item types.

- Add clarifying code comments or documentation explaining why `itemGenericKnown` contains core fields and attachment-specific fields alongside common base metadata.
- Ensure unit tests cover serialization and validation of diverse item types (e.g. `attachment`, `note`, `book`, `annotation`).