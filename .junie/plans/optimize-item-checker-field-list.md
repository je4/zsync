---
sessionId: session-260823-112124-t1fs
---

# Requirements

### Overview & Goals
Ziel ist es, die Datenstruktur für Feldlisten in `ItemChecker` (`pkg/zotero/model/itemChecker.go`) optimal auszulegen, um:
- Minimale Speicherbelegung und keine GC-Scans für Dummy-Werte zu gewährleisten.
- Schnelle Validierung von Feldern pro `ItemType` zu ermöglichen.
- Eine klare und typsichere API für die Validierung bereitzustellen.

### Scope
- **In Scope:**
  - Optimierung des Typs `fieldList` / `ItemChecker.typeFields` in `pkg/zotero/model/itemChecker.go`.
  - Bereitstellung von Zugriffsmethoden zur Feldvalidierung.
  - Generierung oder Initialisierung aus dem Zotero-Schema (`zotero_schema.json`).
  - Unit-Tests und Benchmarks.
- **Out of Scope:**
  - Änderungen an anderen unbeteiligten Model-Strukturen.

# Technical Design

### Current Implementation
In `pkg/zotero/model/itemChecker.go`:
```go
package model

type fieldList map[string]any
type ItemChecker struct {
	typeFields map[string]fieldList
}
```
Aktuell belegt `map[string]any` 16 Bytes pro Wert für das Interface und verursacht unnötigen GC-Overhead.

### Key Decisions
1. **Datenstruktur für Set-Lookups:**
   - **Empfehlung 1:** `map[string]struct{}` wenn schnelles $O(1)$-Hashen gewünscht ist, bei 0 Bytes Wert-Overhead.
   - **Empfehlung 2:** Sortiertes `[]string` mit `slices.BinarySearch` wenn minimaler Speicherverbrauch und hohe Cache-Lokalität im Vordergrund stehen (ideal für $\le 40$ Felder pro Item-Typ).
2. **Generierung vs. Runtime-Map:**
   - Die Feldlisten können entweder statisch im Generator generiert werden oder zur Laufzeit aus `zotero_schema.json` geladen werden.

### Proposed Architecture
```mermaid
graph LR
    Schema[zotero_schema.json] --> Checker[ItemChecker]
    Checker -->|HasField| Validation[Field Validation]
```

### Components
- `pkg/zotero/model/itemChecker.go`:
  - Definition von `ItemChecker` und `HasField(itemType, field string) bool`.
- `pkg/zotero/model/item_checker_test.go`:
  - Benchmarks zum Vergleich von `map[string]struct{}`, `map[string]any` und `slices.BinarySearch`.

# Testing

### Validation Approach
- Erstellen von Go-Benchmarks (`BenchmarkFieldLookup_MapAny`, `BenchmarkFieldLookup_MapStruct`, `BenchmarkFieldLookup_BinarySearchSlice`) in `pkg/zotero/model/item_checker_test.go`.
- Validieren der Speicherallokationen mit `testing.AllocsPerRun` oder `go test -benchmem`.
- Sicherstellen der funktionalen Korrektheit aller Feldprüfungen für bestehende Zotero-Typen.

# Delivery Steps

###   Step 1: ItemChecker Datenstruktur und API definieren
Definiere die Datenstruktur für `ItemChecker` und Feldvalidierung.

- Ersetze `type fieldList map[string]any` in `pkg/zotero/model/itemChecker.go` durch ein typisiertes Set (`map[string]struct{}` oder sortiertes `[]string` mit `slices.BinarySearch`).
- Implementiere Lookup-Methoden wie `HasField(itemType, field string) bool` und `GetFields(itemType string) []string`.

###   Step 2: Schema-Integration und Tests implementieren
Erweitere den Schema-Generator oder die Initialisierungslogik, um die Feldlisten für Item-Typen automatisch zu befüllen.

- Aktualisiere `pkg/zotero/model/generator/main.go` oder füge einen Parser für `zotero_schema.json` hinzu.
- Befülle `ItemChecker.typeFields` zur Initialisierung mit den sortierten/validierten Feldlisten pro `ItemType`.
- Ergänze Unit-Tests und Benchmarks in `pkg/zotero/model/item_checker_test.go` zur Verifikation von Korrektheit und Performance.