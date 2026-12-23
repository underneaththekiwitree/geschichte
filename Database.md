# EXPLORE DATABASE

**Setup prüfen / installieren**
`which sqlite3 && sqlite3 --version` (oder: `brew install sqlite`)

**Datenbank öffnen** *(Tipp: vorher App stoppen oder Kopie anlegen)*
`sqlite3 history.db`

**Wichtige Befehle im `sqlite3`-Prompt**
- `.headers on` & `.mode column` – Spaltenköpfe und Tabellenansicht aktivieren
- `.tables` – Alle Tabellen anzeigen (`epochs`, `events`, `event_images`)
- `.schema events` – `CREATE TABLE`-Statement inkl. Fremdschlüssel anzeigen
- `PRAGMA table_info(events);` – Spalten, Datentypen, `NOT NULL` und Defaults
- `.quit` – Shell beenden

**Wichtige SQL-Abfragen**
- Epochen: `SELECT id, name FROM epochs ORDER BY id;`
- Ereignisse: `SELECT e.id, e.year, ep.name AS epoch, e.title FROM events e LEFT JOIN epochs ep ON e.epoch_id = ep.id ORDER BY e.year;`
- Bilder: `SELECT id, event_id, filename FROM event_images;`
- Einzeiler: `sqlite3 -header -column history.db "PRAGMA table_info(events);"`