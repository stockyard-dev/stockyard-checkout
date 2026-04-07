package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct{ db *sql.DB }

type Item struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Category  string `json:"category"`
	Status    string `json:"status"` // available, checked_out
	Notes     string `json:"notes"`
	CreatedAt string `json:"created_at"`
}

type Loan struct {
	ID            int64  `json:"id"`
	ItemID        int64  `json:"item_id"`
	ItemName      string `json:"item_name"`
	BorrowerName  string `json:"borrower_name"`
	BorrowerEmail string `json:"borrower_email"`
	CheckedOut    string `json:"checked_out"`
	DueDate       string `json:"due_date"`
	ReturnedAt    string `json:"returned_at"`
	Notes         string `json:"notes"`
	Overdue       bool   `json:"overdue"`
}

type Stats struct {
	TotalItems int `json:"total_items"`
	CheckedOut int `json:"checked_out"`
	Available  int `json:"available"`
	Overdue    int `json:"overdue"`
	TotalLoans int `json:"total_loans"`
}

const schema = `
CREATE TABLE IF NOT EXISTS items (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	category TEXT DEFAULT '',
	notes TEXT DEFAULT '',
	created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS loans (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	item_id INTEGER NOT NULL REFERENCES items(id),
	borrower_name TEXT NOT NULL,
	borrower_email TEXT DEFAULT '',
	checked_out DATETIME DEFAULT CURRENT_TIMESTAMP,
	due_date TEXT DEFAULT '',
	returned_at TEXT DEFAULT '',
	notes TEXT DEFAULT ''
);
CREATE TABLE IF NOT EXISTS extras (
	resource TEXT NOT NULL,
	record_id TEXT NOT NULL,
	data TEXT NOT NULL DEFAULT '{}',
	PRIMARY KEY(resource, record_id)
);
`

func Open(dataDir string) (*Store, error) {
	os.MkdirAll(dataDir, 0755)
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "checkout.db")+"?_journal=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) CreateItem(name, category, notes string) (int64, error) {
	r, err := s.db.Exec(`INSERT INTO items (name, category, notes) VALUES (?,?,?)`, name, category, notes)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

func (s *Store) ListItems(category, search string) ([]Item, error) {
	q := `SELECT id, name, category, notes, created_at FROM items WHERE 1=1`
	var args []any
	if category != "" {
		q += ` AND category = ?`
		args = append(args, category)
	}
	if search != "" {
		q += ` AND name LIKE ?`
		args = append(args, "%"+search+"%")
	}
	q += ` ORDER BY name`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []Item
	for rows.Next() {
		var it Item
		rows.Scan(&it.ID, &it.Name, &it.Category, &it.Notes, &it.CreatedAt)
		// Check if checked out
		var active int
		s.db.QueryRow(`SELECT COUNT(*) FROM loans WHERE item_id = ? AND returned_at = ''`, it.ID).Scan(&active)
		if active > 0 {
			it.Status = "checked_out"
		} else {
			it.Status = "available"
		}
		items = append(items, it)
	}
	return items, nil
}

func (s *Store) DeleteItem(id int64) error {
	s.db.Exec(`DELETE FROM loans WHERE item_id = ?`, id)
	_, err := s.db.Exec(`DELETE FROM items WHERE id = ?`, id)
	return err
}

func (s *Store) ItemCount() int {
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&n)
	return n
}

func (s *Store) CheckOut(itemID int64, borrower, email, dueDate, notes string) (int64, error) {
	// Check if already out
	var active int
	s.db.QueryRow(`SELECT COUNT(*) FROM loans WHERE item_id = ? AND returned_at = ''`, itemID).Scan(&active)
	if active > 0 {
		return 0, fmt.Errorf("item already checked out")
	}
	r, err := s.db.Exec(`INSERT INTO loans (item_id, borrower_name, borrower_email, due_date, notes) VALUES (?,?,?,?,?)`,
		itemID, borrower, email, dueDate, notes)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

func (s *Store) CheckIn(loanID int64) error {
	_, err := s.db.Exec(`UPDATE loans SET returned_at = ? WHERE id = ?`, time.Now().Format("2006-01-02 15:04:05"), loanID)
	return err
}

func (s *Store) ListLoans(activeOnly bool) ([]Loan, error) {
	q := `SELECT l.id, l.item_id, COALESCE(i.name,''), l.borrower_name, l.borrower_email, l.checked_out, l.due_date, l.returned_at, l.notes FROM loans l LEFT JOIN items i ON l.item_id = i.id`
	if activeOnly {
		q += ` WHERE l.returned_at = ''`
	}
	q += ` ORDER BY l.checked_out DESC LIMIT 200`
	rows, err := s.db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	today := time.Now().Format("2006-01-02")
	var loans []Loan
	for rows.Next() {
		var l Loan
		rows.Scan(&l.ID, &l.ItemID, &l.ItemName, &l.BorrowerName, &l.BorrowerEmail, &l.CheckedOut, &l.DueDate, &l.ReturnedAt, &l.Notes)
		if l.ReturnedAt == "" && l.DueDate != "" && l.DueDate < today {
			l.Overdue = true
		}
		loans = append(loans, l)
	}
	return loans, nil
}

func (s *Store) LoanCount() int {
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM loans WHERE returned_at = ''`).Scan(&n)
	return n
}

func (s *Store) GetStats() Stats {
	var st Stats
	s.db.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&st.TotalItems)
	s.db.QueryRow(`SELECT COUNT(*) FROM loans WHERE returned_at = ''`).Scan(&st.CheckedOut)
	st.Available = st.TotalItems - st.CheckedOut
	today := time.Now().Format("2006-01-02")
	s.db.QueryRow(`SELECT COUNT(*) FROM loans WHERE returned_at = '' AND due_date != '' AND due_date < ?`, today).Scan(&st.Overdue)
	s.db.QueryRow(`SELECT COUNT(*) FROM loans`).Scan(&st.TotalLoans)
	return st
}

// ─── Extras: generic key-value storage for personalization custom fields ───

func (s *Store) GetExtras(resource, recordID string) string {
	var data string
	err := s.db.QueryRow(
		`SELECT data FROM extras WHERE resource=? AND record_id=?`,
		resource, recordID,
	).Scan(&data)
	if err != nil || data == "" {
		return "{}"
	}
	return data
}

func (s *Store) SetExtras(resource, recordID, data string) error {
	if data == "" {
		data = "{}"
	}
	_, err := s.db.Exec(
		`INSERT INTO extras(resource, record_id, data) VALUES(?, ?, ?)
		 ON CONFLICT(resource, record_id) DO UPDATE SET data=excluded.data`,
		resource, recordID, data,
	)
	return err
}

func (s *Store) DeleteExtras(resource, recordID string) error {
	_, err := s.db.Exec(
		`DELETE FROM extras WHERE resource=? AND record_id=?`,
		resource, recordID,
	)
	return err
}

func (s *Store) AllExtras(resource string) map[string]string {
	out := make(map[string]string)
	rows, _ := s.db.Query(
		`SELECT record_id, data FROM extras WHERE resource=?`,
		resource,
	)
	if rows == nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id, data string
		rows.Scan(&id, &data)
		out[id] = data
	}
	return out
}
