# `cmd/mcp` – Zotero MCP-Service (HTTP/HTTPS & stdio)

Ein [Model Context Protocol (MCP)](https://modelcontextprotocol.io/)-Server über **Streamable HTTP(S)** oder **stdio** auf Basis von [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk). Er stellt den bestehenden Zotero-Gruppenbibliotheks-Client aus `pkg/zotero/client` als gut dokumentierte MCP-Tools bereit.

## Funktionen & verfügbare Tools

Alle Tools besitzen ausführliche Beschreibungen, typisierte JSON-Schemas (`jsonschema`-Tags) sowie MCP-`ToolAnnotations` (`readOnlyHint`, `idempotentHint`, `destructiveHint`, `openWorldHint`). Außerdem liefert der Server beim Verbindungsaufbau klare `Instructions` für den empfohlenen Arbeitsablauf.

### Lesen & Suchen (immer aktiv)

| Tool | Beschreibung |
| --- | --- |
| `list_groups` | Listet alle für den API-Key (oder die lokale API) zugänglichen Gruppenbibliotheken samt ID, Name, Item-Anzahl, Rechten und Library-Version. |
| `get_group` | Lädt Metadaten einer einzelnen Gruppe (`groupId`). |
| `search_items` | Sucht Items einer Gruppe über Zotero-Query-Parameter (`q`, `qmode`, `itemType`, `tag`, `collection`, `includeTrashed`, `sort`, `direction`, `limit`, `start`, `since`). Gibt neben `items` auch `totalResults`, `lastModifiedVersion` und `hasMore` zurück. |
| `get_item` | Lädt ein einzelnes Item über seinen Zotero-Key (`key`) inkl. aktueller `version` und aller Felder. |
| `get_items_by_keys` | Lädt bis zu 50 Items in einem Aufruf anhand ihrer Keys (inkl. Papierkorb). |
| `list_collections` | Listet Collections (Ordner) einer Gruppe mit Pagination und optionalem `topOnly`. |
| `get_collection` | Lädt eine einzelne Collection anhand ihres Keys. |
| `list_tags` | Listet alle Tags einer Gruppe (automatisch paginiert, optional ab `sinceVersion`). |
| `get_deleted` | Gibt alle seit `sinceVersion` gelöschten Item-, Collection-, Search- und Tag-Keys zurück. |
| `list_item_types` | Liefert alle gültigen `itemType`-Namen samt englischem Label und Schema-Version aus dem eingebetteten Zotero-Schema (`pkg/zotero/model`). |
| `get_item_type_schema` | Liefert für einen konkreten `itemType` alle erlaubten Felder (inkl. `label` und `baseField`-Aliases) sowie alle erlaubten `creatorTypes` (inkl. `label` und `primary`-Flag). |

### MCP-Resources (Zotero-Schema)

| URI | Beschreibung |
| --- | --- |
| `zotero://schema/item-types` | JSON-Übersicht aller gültigen `itemType`-Namen inkl. Schema-Version, Labels sowie Anzahl der Felder und `creatorTypes`. |
| `zotero://schema/item-types/{itemType}` | Vollständiges JSON-Schema für einen einzelnen `itemType` (Felder inkl. `baseField`, `creatorTypes` inkl. `primary`). |

### Schreiben & Löschen (standardmäßig im Read-Only-Modus gesperrt; aktivierbar über `read_only = false` in der Config)

| Tool | Beschreibung |
| --- | --- |
| `create_item` | Erstellt ein neues Item. Validiert `itemType`, alle Schlüssel in `fields` sowie alle `creators[].creatorType`-Werte gegen das eingebettete Zotero-Schema (Fehlermeldungen verweisen auf `get_item_type_schema`). |
| `update_item` | Aktualisiert ein bestehendes Item sicher per **Load-Merge-Save**: Lädt zuerst das aktuelle Item, prüft optional `expectedVersion` (Optimistic Locking), validiert `fields` und `creators[].creatorType` gegen das Schema des Items, übernimmt nur explizit angegebene Felder, löscht optional Felder über `unsetFields` und speichert zurück. |
| `delete_item` | Löscht ein Item dauerhaft (optional mit `expectedVersion`-Prüfung). Als `destructiveHint: true` markiert. |
| `create_collection` | Erstellt eine neue Collection (optional unter `parentCollection`). |
| `update_collection` | Aktualisiert Name oder `parentCollection` einer Collection per **Load-Merge-Save** (optional mit `expectedVersion`). |
| `delete_collection` | Löscht eine Collection (optional mit `expectedVersion`). Als `destructiveHint: true` markiert. |

## Einschränkungen & Sicherheitshinweise

- **Gruppenbibliotheken & persönliche Bibliothek**: Neben Gruppenbibliotheken (`groupId > 0` bzw. `libraryType: "group"` → `/groups/<groupId>/...`) kann auch die persönliche Bibliothek (`libraryType: "user"`) abgefragt und bearbeitet werden. Lokal nutzt dies `/users/0/...`, in der Cloud `/users/<userId>/...`. `list_groups` liefert dazu das Feld `userLibrary` (`isLocal`, `userId`, `readable`, `writable`). In der Cloud wird vor einem Zugriff auf die persönliche Bibliothek geprüft, ob der konfigurierte API-Key die entsprechenden Berechtigungen (`access.user.library` bzw. `access.user.write`) besitzt; Gruppenbibliotheken bleiben davon unbeeinträchtigt.
- **Konfliktschutz**: Bei `update_item`, `update_collection`, `delete_item` und `delete_collection` kann `expectedVersion` übergeben werden, um parallele Änderungen zu erkennen.
- **Authentifizierung für MCP-Clients**: Über `auth_token` in der TOML-Konfiguration (oder `-auth-token` / `MCP_AUTH_TOKEN`) lässt sich ein `Authorization: Bearer <token>`-Schutz aktivieren.
- **Lokaler Zotero-API-Key**: Steht in der Konfiguration `apikey = "detect"` (oder `-apikey detect`), ruft der Server beim Start über `DetectServerId` und `AuthorizeLocal` automatisch einen lokalen Key vom Zotero-Desktop-Client ab (`POST /local/authorize`, Bestätigung im Zotero-Popup). Ein `ZOTERO_API_KEY` aus Umgebung/`.env` wird dabei nicht verwendet.
- **Read-Only als Standard**: Der Server startet per Default im Read-Only-Modus (`read_only = true`). Die Schreib- und Lösch-Tools bleiben dabei sichtbar, weisen bereits in ihrer Beschreibung (`[DISABLED - READ-ONLY MODE]`) und in den Server-`Instructions` darauf hin und liefern beim Aufruf sofort einen Fehler ohne Änderungen an Zotero vorzunehmen. Für den RW-Modus muss in der TOML-Konfigurationsdatei explizit `read_only = false` gesetzt werden (mit `-readonly` lässt sich Read-Only zusätzlich erzwingen).
- **Transporte**: Standardmäßig läuft der Server über Streamable HTTP(S) (`transport = "http"`). Für lokale MCP-Clients (z. B. Claude Desktop, Cursor, JetBrains, VS Code) kann über `transport = "stdio"` in der Config oder das Flag `-stdio` der `stdio`-Transport genutzt werden. Im `stdio`-Modus werden HTTP-/TLS-Optionen, `auth_token`, `/healthz` und `accesslog` ignoriert; Logs gehen ausschließlich auf `stderr` bzw. in `logfile`.
- **Health-Check**: `GET /healthz` liefert Statusinformationen als JSON (ohne Bearer-Token, nur im HTTP(S)-Modus).

## Starten

### Mit Konfigurationsdatei (empfohlen für HTTPS)

Ohne `-c` verwendet der Server standardmäßig `~/.zoteromcp/zoteromcp.toml`, falls die Datei existiert (sonst greifen die eingebauten Defaults):

```bash
mkdir -p ~/.zoteromcp
cp configs/zoteromcp.toml-template ~/.zoteromcp/zoteromcp.toml
go run ./cmd/mcp
```

Alternativ kann eine andere Datei explizit angegeben werden:

```bash
go run ./cmd/mcp -c zoteromcp.toml
```

### Direkt per Flags / Umgebungsvariablen

HTTP lokal (per Default Read-Only):

```bash
export ZOTERO_API_KEY="dein-zotero-api-key"
go run ./cmd/mcp -listen 127.0.0.1:8080 -path /mcp
```

HTTPS mit Zertifikat und Bearer-Token:

```bash
export ZOTERO_API_KEY="dein-zotero-api-key"
export MCP_AUTH_TOKEN="ein-langes-geheimes-token"
go run ./cmd/mcp \
  -listen 0.0.0.0:8443 \
  -path /mcp \
  -tls \
  -cert /etc/ssl/certs/fullchain.pem \
  -key /etc/ssl/private/privkey.pem
```

### Per `stdio` (für lokale MCP-Clients)

```bash
export ZOTERO_API_KEY="dein-zotero-api-key"
go run ./cmd/mcp -stdio
```

Beispiel-Konfiguration in einem lokalen MCP-Client (z. B. Claude Desktop / VS Code / Cursor):

```json
{
  "mcpServers": {
    "zotero": {
      "command": "/pfad/zu/zoteromcp",
      "args": ["-stdio"],
      "env": {
        "ZOTERO_API_KEY": "dein-zotero-api-key"
      }
    }
  }
}
```

Alternativ kann `transport = "stdio"` in der TOML-Konfiguration gesetzt und das Binary mit `["-c", "/pfad/zu/zoteromcp.toml"]` gestartet werden (z. B. um `read_only = false` für den RW-Modus zu aktivieren).

## Verbindung testen

Mit dem MCP Inspector (HTTP):

```bash
npx @modelcontextprotocol/inspector --transport http --server-url http://127.0.0.1:8080/mcp
```

Mit dem MCP Inspector (`stdio`):

```bash
npx @modelcontextprotocol/inspector go run ./cmd/mcp -stdio
```

Health-Check:

```bash
curl http://127.0.0.1:8080/healthz
```
