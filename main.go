package main

import (
	"database/sql"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const basePath = "/geschichte"

type Epoch struct {
	ID   int
	Name string
}

type EventImage struct {
	ID       int
	EventID  int
	Filename string
}

type Event struct {
	ID          int
	EpochID     int
	EpochName   string
	Year        int
	Title       string
	Description string
	Images      []EventImage
}

type IndexData struct {
	Epochs []Epoch
	Events []Event
}

var (
	db   *sql.DB
	tmpl *template.Template
)

func main() {
	if err := os.MkdirAll("./uploads", 0755); err != nil {
		log.Fatal("Fehler beim Erstellen des Upload-Ordners:", err)
	}

	var err error
	db, err = sql.Open("sqlite", "./history.db")
	if err != nil {
		log.Fatal("Datenbankfehler:", err)
	}
	defer db.Close()

	_, _ = db.Exec("PRAGMA foreign_keys = ON;")

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS epochs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE
	);`)
	if err != nil {
		log.Fatal("Tabellenfehler (epochs):", err)
	}

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS events (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		epoch_id INTEGER NOT NULL DEFAULT 1,
		year INTEGER NOT NULL,
		title TEXT NOT NULL,
		description TEXT NOT NULL,
		FOREIGN KEY(epoch_id) REFERENCES epochs(id) ON DELETE RESTRICT
	);`)
	if err != nil {
		log.Fatal("Tabellenfehler (events):", err)
	}

	// Migration für bestehende events-Tabellen ohne epoch_id
	var colCount int
	_ = db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('events') WHERE name = 'epoch_id'").Scan(&colCount)
	if colCount == 0 {
		_, _ = db.Exec("ALTER TABLE events ADD COLUMN epoch_id INTEGER NOT NULL DEFAULT 1;")
	}

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS event_images (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		event_id INTEGER NOT NULL,
		filename TEXT NOT NULL,
		FOREIGN KEY(event_id) REFERENCES events(id) ON DELETE CASCADE
	);`)
	if err != nil {
		log.Fatal("Tabellenfehler (event_images):", err)
	}

	// Sicherstellen, dass mindestens eine Standard-Epoche existiert
	var epochTotal int
	_ = db.QueryRow("SELECT COUNT(*) FROM epochs").Scan(&epochTotal)
	if epochTotal == 0 {
		_, _ = db.Exec("INSERT INTO epochs (name) VALUES ('Allgemein');")
	}

	var firstEpochID int
	_ = db.QueryRow("SELECT id FROM epochs ORDER BY id ASC LIMIT 1").Scan(&firstEpochID)
	if firstEpochID > 0 {
		_, _ = db.Exec("UPDATE events SET epoch_id = ? WHERE epoch_id IS NULL OR epoch_id = 0 OR epoch_id NOT IN (SELECT id FROM epochs);", firstEpochID)
	}

	tmpl = template.Must(template.ParseGlob("templates/*.html"))

	appMux := http.NewServeMux()
	appMux.Handle("GET /uploads/", http.StripPrefix("/uploads/", http.FileServer(http.Dir("./uploads"))))

	appMux.HandleFunc("GET /{$}", handleIndex)
	appMux.HandleFunc("POST /events", handleCreateEvent)
	appMux.HandleFunc("POST /events/{id}/update", handleUpdateEvent)
	appMux.HandleFunc("POST /events/{id}/delete", handleDeleteEvent)
	appMux.HandleFunc("POST /images/{id}/delete", handleDeleteImage)

	appMux.HandleFunc("POST /epochs", handleCreateEpoch)
	appMux.HandleFunc("POST /epochs/{id}/update", handleUpdateEpoch)
	appMux.HandleFunc("POST /epochs/{id}/delete", handleDeleteEpoch)

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+basePath, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, basePath+"/", http.StatusMovedPermanently)
	})
	mux.Handle(basePath+"/", http.StripPrefix(basePath, appMux))

	fmt.Println("Geschichte läuft auf http://0.0.0.0:8888" + basePath + "/")
	log.Fatal(http.ListenAndServe(":8888", mux))
}

func redirectApp(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, basePath+"/", http.StatusSeeOther)
}

func saveUploadedImages(r *http.Request, eventID int) {
	if r.MultipartForm == nil || r.MultipartForm.File == nil {
		return
	}
	files := r.MultipartForm.File["images"]
	for _, fileHeader := range files {
		if fileHeader.Filename == "" {
			continue
		}
		file, err := fileHeader.Open()
		if err != nil {
			continue
		}

		ext := filepath.Ext(fileHeader.Filename)
		newFilename := fmt.Sprintf("%d_%d%s", eventID, time.Now().UnixNano(), ext)
		dstPath := filepath.Join("./uploads", newFilename)

		dst, err := os.Create(dstPath)
		if err != nil {
			file.Close()
			continue
		}

		_, err = io.Copy(dst, file)
		file.Close()
		dst.Close()

		if err == nil {
			_, _ = db.Exec("INSERT INTO event_images (event_id, filename) VALUES (?, ?)", eventID, newFilename)
		}
	}
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	epochRows, err := db.Query("SELECT id, name FROM epochs ORDER BY id ASC")
	if err != nil {
		http.Error(w, "Fehler beim Laden der Epochen", http.StatusInternalServerError)
		return
	}
	defer epochRows.Close()

	var epochs []Epoch
	for epochRows.Next() {
		var ep Epoch
		if err := epochRows.Scan(&ep.ID, &ep.Name); err == nil {
			epochs = append(epochs, ep)
		}
	}

	rows, err := db.Query(`
		SELECT e.id, e.epoch_id, COALESCE(ep.name, 'Ohne Epoche'), e.year, e.title, e.description
		FROM events e
		LEFT JOIN epochs ep ON e.epoch_id = ep.id
		ORDER BY e.year ASC, e.id ASC
	`)
	if err != nil {
		http.Error(w, "Fehler beim Laden der Ereignisse", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	var events []Event
	eventMap := make(map[int]int)

	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.EpochID, &e.EpochName, &e.Year, &e.Title, &e.Description); err != nil {
			http.Error(w, "Scan-Fehler", http.StatusInternalServerError)
			return
		}
		eventMap[e.ID] = len(events)
		events = append(events, e)
	}

	imgRows, err := db.Query("SELECT id, event_id, filename FROM event_images ORDER BY id ASC")
	if err == nil {
		defer imgRows.Close()
		for imgRows.Next() {
			var img EventImage
			if err := imgRows.Scan(&img.ID, &img.EventID, &img.Filename); err == nil {
				if idx, ok := eventMap[img.EventID]; ok {
					events[idx].Images = append(events[idx].Images, img)
				}
			}
		}
	}

	data := IndexData{
		Epochs: epochs,
		Events: events,
	}

	if err := tmpl.ExecuteTemplate(w, "index.html", data); err != nil {
		log.Println("Template-Fehler:", err)
	}
}

func handleCreateEvent(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Ungültige Formulardaten", http.StatusBadRequest)
		return
	}

	epochID, err := strconv.Atoi(strings.TrimSpace(r.FormValue("epoch_id")))
	year, yearErr := strconv.Atoi(strings.TrimSpace(r.FormValue("year")))
	title := strings.TrimSpace(r.FormValue("title"))
	description := strings.TrimSpace(r.FormValue("description"))

	if err != nil || epochID <= 0 || yearErr != nil || title == "" || description == "" {
		http.Error(w, "Bitte Epoche, Jahr (Zahl), Titel und Erklärung ausfüllen.", http.StatusBadRequest)
		return
	}

	_, err = db.Exec("INSERT INTO events (epoch_id, year, title, description) VALUES (?, ?, ?, ?)", epochID, year, title, description)
	if err != nil {
		http.Error(w, "Fehler beim Speichern", http.StatusInternalServerError)
		return
	}
	redirectApp(w, r)
}

func handleUpdateEvent(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Ungültige Ereignis-ID", http.StatusBadRequest)
		return
	}

	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Error(w, "Ungültige Formulardaten oder Datei zu groß", http.StatusBadRequest)
		return
	}

	epochID, epochErr := strconv.Atoi(strings.TrimSpace(r.FormValue("epoch_id")))
	year, yearErr := strconv.Atoi(strings.TrimSpace(r.FormValue("year")))
	title := strings.TrimSpace(r.FormValue("title"))
	description := strings.TrimSpace(r.FormValue("description"))

	if epochErr != nil || epochID <= 0 || yearErr != nil || title == "" || description == "" {
		http.Error(w, "Bitte Epoche, Jahr (Zahl), Titel und Erklärung ausfüllen.", http.StatusBadRequest)
		return
	}

	_, err = db.Exec("UPDATE events SET epoch_id = ?, year = ?, title = ?, description = ? WHERE id = ?", epochID, year, title, description, id)
	if err != nil {
		http.Error(w, "Fehler beim Aktualisieren", http.StatusInternalServerError)
		return
	}

	saveUploadedImages(r, id)

	redirectApp(w, r)
}

func handleDeleteEvent(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Ungültige Ereignis-ID", http.StatusBadRequest)
		return
	}

	rows, err := db.Query("SELECT filename FROM event_images WHERE event_id = ?", id)
	if err == nil {
		for rows.Next() {
			var fname string
			if rows.Scan(&fname) == nil {
				_ = os.Remove(filepath.Join("./uploads", fname))
			}
		}
		rows.Close()
	}

	_, err = db.Exec("DELETE FROM events WHERE id = ?", id)
	if err != nil {
		http.Error(w, "Fehler beim Löschen", http.StatusInternalServerError)
		return
	}
	redirectApp(w, r)
}

func handleDeleteImage(w http.ResponseWriter, r *http.Request) {
	imgID, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Ungültige Bild-ID", http.StatusBadRequest)
		return
	}

	var filename string
	err = db.QueryRow("SELECT filename FROM event_images WHERE id = ?", imgID).Scan(&filename)
	if err == nil {
		_ = os.Remove(filepath.Join("./uploads", filename))
		_, _ = db.Exec("DELETE FROM event_images WHERE id = ?", imgID)
	}

	redirectApp(w, r)
}

func handleCreateEpoch(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Ungültige Formulardaten", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		http.Error(w, "Bitte einen Epochen-Namen angeben.", http.StatusBadRequest)
		return
	}
	_, err := db.Exec("INSERT INTO epochs (name) VALUES (?)", name)
	if err != nil {
		http.Error(w, "Epoche konnte nicht angelegt werden (evtl. Name bereits vergeben).", http.StatusBadRequest)
		return
	}
	redirectApp(w, r)
}

func handleUpdateEpoch(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Ungültige Epochen-ID", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Ungültige Formulardaten", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		http.Error(w, "Bitte einen Epochen-Namen angeben.", http.StatusBadRequest)
		return
	}
	_, err = db.Exec("UPDATE epochs SET name = ? WHERE id = ?", name, id)
	if err != nil {
		http.Error(w, "Fehler beim Aktualisieren der Epoche", http.StatusInternalServerError)
		return
	}
	redirectApp(w, r)
}

func handleDeleteEpoch(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		http.Error(w, "Ungültige Epochen-ID", http.StatusBadRequest)
		return
	}

	var totalEpochs int
	_ = db.QueryRow("SELECT COUNT(*) FROM epochs").Scan(&totalEpochs)
	if totalEpochs <= 1 {
		http.Error(w, "Die letzte verbleibende Epoche kann nicht gelöscht werden.", http.StatusBadRequest)
		return
	}

	var eventCount int
	_ = db.QueryRow("SELECT COUNT(*) FROM events WHERE epoch_id = ?", id).Scan(&eventCount)
	if eventCount > 0 {
		http.Error(w, "Diese Epoche enthält noch Ereignisse. Bitte ordne diese Ereignisse zuerst einer anderen Epoche zu.", http.StatusBadRequest)
		return
	}

	_, err = db.Exec("DELETE FROM epochs WHERE id = ?", id)
	if err != nil {
		http.Error(w, "Fehler beim Löschen der Epoche", http.StatusInternalServerError)
		return
	}
	redirectApp(w, r)
}
