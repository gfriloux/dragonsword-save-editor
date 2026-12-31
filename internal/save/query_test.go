package save

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The fixtures in this file are synthetic: a tiny made-up schema, no real save
// and no game data, so every test here runs under a plain `go test ./...`
// (no DSA_SAVE). See issue #8.

// fixtureSchema is a made-up schema covering the shapes query.go has to deal
// with: a single-column primary key, a composite primary key, a table without
// any primary key, and an AUTOINCREMENT table (which makes SQLite create its
// internal sqlite_sequence table).
var fixtureSchema = []string{
	`CREATE TABLE tb_item (
		ITEM_ID INTEGER PRIMARY KEY,
		NAME    TEXT NOT NULL DEFAULT 'none',
		QTY     INTEGER,
		RATE    REAL,
		DATA    BLOB
	)`,
	`INSERT INTO tb_item (ITEM_ID, NAME, QTY, RATE, DATA) VALUES
		(1, 'potion', 5, 1.5, X'DEADBEEF'),
		(2, 'elixir', 2, 0.25, NULL),
		(3, 'herb', NULL, NULL, NULL)`,
	`CREATE TABLE tb_slot (
		CHAR_ID INTEGER NOT NULL,
		SLOT    INTEGER NOT NULL,
		ITEM    TEXT,
		PRIMARY KEY (CHAR_ID, SLOT)
	)`,
	`INSERT INTO tb_slot (CHAR_ID, SLOT, ITEM) VALUES
		(1, 1, 'sword'), (1, 2, 'shield'), (2, 1, 'bow')`,
	`CREATE TABLE tb_log (MSG TEXT, LVL INTEGER)`,
	`INSERT INTO tb_log (MSG, LVL) VALUES ('boot', 1), ('dup', 2), ('dup', 2)`,
	`CREATE TABLE tb_seq (ID INTEGER PRIMARY KEY AUTOINCREMENT, V TEXT)`,
	`INSERT INTO tb_seq (V) VALUES ('a')`,
	`CREATE TABLE tb_many (N INTEGER PRIMARY KEY)`,
	`WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM c WHERE n < 205)
		INSERT INTO tb_many (N) SELECT n FROM c`,
}

func seedFixture(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, q := range fixtureSchema {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("seed %q: %v", q, err)
		}
	}
}

// newPlainSave returns a Save backed by a plaintext temp-file database holding
// the fixture schema. query.go only ever talks to the plaintext *sql.DB, so no
// encryption is involved here (the encrypted path is covered in save_test.go).
func newPlainSave(t *testing.T) *Save {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plain.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	seedFixture(t, db)
	return &Save{db: db}
}

// hostileIdents are identifiers validIdent must refuse: they are what an
// injection attempt through a table/column name looks like.
var hostileIdents = []string{
	"",
	"tb item",
	"tb_item; DROP TABLE tb_item",
	"tb_item;",
	`tb_item"`,
	`tb_item" WHERE 1=1 --`,
	`"; DROP TABLE tb_item; --`,
	"tb_item'",
	"tb_item--",
	"tb_item/**/",
	"tb-item",
	"tb.item",
	"main.tb_item",
	"[tb_item]",
	"`tb_item`",
	"tb_item\x00",
	"tb_item\n",
	"tb_item\t",
	"tb_itém",
	"ｔｂ", // fullwidth letters
	"tb_item)",
	"(tb_item",
	"tb_item=1",
	"*",
	"%",
	strings.Repeat("a", 129),
}

func TestValidIdent(t *testing.T) {
	valid := []string{
		"a", "Z", "_", "_x", "tb_item", "ITEM_CID", "tb_stackable_item",
		"t1", "123", "a1_B2", strings.Repeat("a", 128),
	}
	for _, s := range valid {
		if !validIdent(s) {
			t.Errorf("validIdent(%q) = false, want true", s)
		}
	}
	for _, s := range hostileIdents {
		if validIdent(s) {
			t.Errorf("validIdent(%q) = true, want false", s)
		}
	}
}

func TestQuoteIdent(t *testing.T) {
	cases := map[string]string{
		"tb_item":              `"tb_item"`,
		"":                     `""`,
		`a"b`:                  `"a""b"`,
		`"`:                    `""""`,
		`a"; DROP TABLE x; --`: `"a""; DROP TABLE x; --"`,
	}
	for in, want := range cases {
		if got := quoteIdent(in); got != want {
			t.Errorf("quoteIdent(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestTables(t *testing.T) {
	s := newPlainSave(t)
	got, err := s.Tables()
	if err != nil {
		t.Fatal(err)
	}
	// Sorted, and SQLite's own sqlite_sequence (created by AUTOINCREMENT) hidden.
	want := []string{"tb_item", "tb_log", "tb_many", "tb_seq", "tb_slot"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Tables() = %v, want %v", got, want)
	}
}

// Only SQLite's reserved prefix "sqlite_" is hidden. A user table whose name
// merely starts with "sqlite" is listed (issue #12: the underscore of the LIKE
// pattern used to match any character).
func TestTablesNamedLikeSqlite(t *testing.T) {
	s := newPlainSave(t)
	for _, name := range []string{"sqlite", "sqlitex", "SqliteStats", "sqlite1_data"} {
		if _, err := s.Exec(`CREATE TABLE ` + name + ` (a)`); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Tables()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"SqliteStats", "sqlite", "sqlite1_data", "sqlitex",
		"tb_item", "tb_log", "tb_many", "tb_seq", "tb_slot",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Tables() = %v, want %v", got, want)
	}
}

func TestTablesEmptyDatabase(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "empty.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := (&Save{db: db}).Tables()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("Tables() on an empty database = %v, want none", got)
	}
}

func TestColumns(t *testing.T) {
	s := newPlainSave(t)

	got, err := s.Columns("tb_item")
	if err != nil {
		t.Fatal(err)
	}
	want := []Column{
		{Name: "ITEM_ID", Type: "INTEGER", PrimaryKey: true},
		// PRAGMA table_info reports the default as SQL source text, quotes included.
		{Name: "NAME", Type: "TEXT", NotNull: true, DefaultValue: "'none'"},
		{Name: "QTY", Type: "INTEGER"},
		{Name: "RATE", Type: "REAL"},
		{Name: "DATA", Type: "BLOB"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Columns(tb_item) =\n %+v\nwant\n %+v", got, want)
	}

	// Every member of a composite primary key is flagged.
	got, err = s.Columns("tb_slot")
	if err != nil {
		t.Fatal(err)
	}
	want = []Column{
		{Name: "CHAR_ID", Type: "INTEGER", NotNull: true, PrimaryKey: true},
		{Name: "SLOT", Type: "INTEGER", NotNull: true, PrimaryKey: true},
		{Name: "ITEM", Type: "TEXT"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Columns(tb_slot) =\n %+v\nwant\n %+v", got, want)
	}

	// A table without a primary key flags nothing.
	got, err = s.Columns("tb_log")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got {
		if c.PrimaryKey {
			t.Errorf("tb_log.%s flagged as primary key", c.Name)
		}
	}
	if len(got) != 2 {
		t.Fatalf("Columns(tb_log) = %+v, want 2 columns", got)
	}
}

// Current behaviour: PRAGMA table_info on an unknown table yields no rows, so
// Columns reports "no columns" rather than an error.
func TestColumnsUnknownTable(t *testing.T) {
	s := newPlainSave(t)
	got, err := s.Columns("tb_missing")
	if err != nil {
		t.Fatalf("Columns(tb_missing) error = %v, want nil", err)
	}
	if len(got) != 0 {
		t.Fatalf("Columns(tb_missing) = %+v, want none", got)
	}
}

func TestRowCount(t *testing.T) {
	s := newPlainSave(t)
	for table, want := range map[string]int{
		"tb_item": 3, "tb_slot": 3, "tb_log": 3, "tb_seq": 1, "tb_many": 205,
	} {
		got, err := s.RowCount(table)
		if err != nil {
			t.Fatalf("RowCount(%s): %v", table, err)
		}
		if got != want {
			t.Errorf("RowCount(%s) = %d, want %d", table, got, want)
		}
	}
	if _, err := s.RowCount("tb_missing"); err == nil {
		t.Error("RowCount on an unknown table returned no error")
	}
}

func TestRows(t *testing.T) {
	s := newPlainSave(t)
	cols, data, err := s.Rows("tb_item", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"ITEM_ID", "NAME", "QTY", "RATE", "DATA"}; !reflect.DeepEqual(cols, want) {
		t.Fatalf("cols = %v, want %v", cols, want)
	}
	// Values are normalised to int64 / float64 / string / nil; a BLOB comes back
	// as a string holding its raw bytes.
	want := [][]any{
		{int64(1), "potion", int64(5), 1.5, "\xde\xad\xbe\xef"},
		{int64(2), "elixir", int64(2), 0.25, nil},
		{int64(3), "herb", nil, nil, nil},
	}
	if !reflect.DeepEqual(data, want) {
		t.Fatalf("data =\n %#v\nwant\n %#v", data, want)
	}
}

func TestRowsPaging(t *testing.T) {
	s := newPlainSave(t)
	first := func(data [][]any) int64 { return data[0][0].(int64) }

	_, page, err := s.Rows("tb_many", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 10 || first(page) != 1 {
		t.Fatalf("limit 10 offset 0: %d rows starting at %v", len(page), page[0][0])
	}

	_, page, err = s.Rows("tb_many", 10, 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 5 || first(page) != 201 {
		t.Fatalf("limit 10 offset 200: %d rows starting at %v, want 5 from 201", len(page), page[0][0])
	}

	// Past the end: the column names are still reported, with no row.
	cols, page, err := s.Rows("tb_many", 10, 205)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 0 || !reflect.DeepEqual(cols, []string{"N"}) {
		t.Fatalf("offset past the end: cols %v, %d rows", cols, len(page))
	}

	// A non-positive limit falls back to the default page of 200.
	for _, limit := range []int{0, -1} {
		_, page, err = s.Rows("tb_many", limit, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) != 200 {
			t.Errorf("limit %d: %d rows, want the default 200", limit, len(page))
		}
	}

	// A larger limit is honoured as given.
	_, page, err = s.Rows("tb_many", 1000, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 205 {
		t.Errorf("limit 1000: %d rows, want 205", len(page))
	}

	if _, _, err := s.Rows("tb_missing", 10, 0); err == nil {
		t.Error("Rows on an unknown table returned no error")
	}
}

// fixtureDump captures the whole fixture so a test can prove a refused call
// changed nothing.
func fixtureDump(t *testing.T, s *Save) map[string][][]any {
	t.Helper()
	tables, err := s.Tables()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][][]any{}
	for _, table := range tables {
		_, data, err := s.Rows(table, 1000, 0)
		if err != nil {
			t.Fatal(err)
		}
		out[table] = data
	}
	return out
}

// Hostile identifiers are refused by every entry point that builds SQL from a
// name, before anything reaches the database.
func TestHostileIdentifiersRejected(t *testing.T) {
	s := newPlainSave(t)
	before := fixtureDump(t, s)

	for _, bad := range hostileIdents {
		if _, err := s.Columns(bad); err == nil {
			t.Errorf("Columns(%q) returned no error", bad)
		}
		if _, err := s.RowCount(bad); err == nil {
			t.Errorf("RowCount(%q) returned no error", bad)
		}
		if _, _, err := s.Rows(bad, 10, 0); err == nil {
			t.Errorf("Rows(%q) returned no error", bad)
		}
		if err := s.UpdateCell(bad, map[string]any{"ITEM_ID": 1}, "QTY", 99); err == nil {
			t.Errorf("UpdateCell(table %q) returned no error", bad)
		}
		if err := s.UpdateCell("tb_item", map[string]any{"ITEM_ID": 1}, bad, 99); err == nil {
			t.Errorf("UpdateCell(column %q) returned no error", bad)
		}
		if err := s.UpdateCell("tb_item", map[string]any{bad: 1}, "QTY", 99); err == nil {
			t.Errorf("UpdateCell(key column %q) returned no error", bad)
		}
		// One bad key column is enough, even next to a valid one.
		if err := s.UpdateCell("tb_item", map[string]any{"ITEM_ID": 1, bad: 1}, "QTY", 99); err == nil {
			t.Errorf("UpdateCell(key columns ITEM_ID + %q) returned no error", bad)
		}
	}

	if after := fixtureDump(t, s); !reflect.DeepEqual(before, after) {
		t.Fatal("a call with a hostile identifier changed the database")
	}
}

func queryOne[T any](t *testing.T, s *Save, query string, args ...any) T {
	t.Helper()
	var v T
	if err := s.db.QueryRow(query, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return v
}

func TestUpdateCellSinglePrimaryKey(t *testing.T) {
	s := newPlainSave(t)
	if err := s.UpdateCell("tb_item", map[string]any{"ITEM_ID": 2}, "QTY", 42); err != nil {
		t.Fatal(err)
	}
	if got := queryOne[int](t, s, `SELECT QTY FROM tb_item WHERE ITEM_ID = 2`); got != 42 {
		t.Errorf("QTY of item 2 = %d, want 42", got)
	}
	// Neighbouring rows are untouched.
	if got := queryOne[int](t, s, `SELECT QTY FROM tb_item WHERE ITEM_ID = 1`); got != 5 {
		t.Errorf("QTY of item 1 = %d, want 5 (untouched)", got)
	}

	// Other value types: text, real, NULL.
	if err := s.UpdateCell("tb_item", map[string]any{"ITEM_ID": 2}, "NAME", "it's \"quoted\"; --"); err != nil {
		t.Fatal(err)
	}
	if got := queryOne[string](t, s, `SELECT NAME FROM tb_item WHERE ITEM_ID = 2`); got != "it's \"quoted\"; --" {
		t.Errorf("NAME of item 2 = %q", got)
	}
	if err := s.UpdateCell("tb_item", map[string]any{"ITEM_ID": 2}, "RATE", 3.75); err != nil {
		t.Fatal(err)
	}
	if got := queryOne[float64](t, s, `SELECT RATE FROM tb_item WHERE ITEM_ID = 2`); got != 3.75 {
		t.Errorf("RATE of item 2 = %v, want 3.75", got)
	}
	if err := s.UpdateCell("tb_item", map[string]any{"ITEM_ID": 1}, "QTY", nil); err != nil {
		t.Fatal(err)
	}
	if got := queryOne[sql.NullInt64](t, s, `SELECT QTY FROM tb_item WHERE ITEM_ID = 1`); got.Valid {
		t.Errorf("QTY of item 1 = %v, want NULL", got.Int64)
	}

	// A key value arriving as float64 (what encoding/json produces) still matches.
	if err := s.UpdateCell("tb_item", map[string]any{"ITEM_ID": float64(3)}, "QTY", 7); err != nil {
		t.Fatalf("float64 key value: %v", err)
	}
	if got := queryOne[int](t, s, `SELECT QTY FROM tb_item WHERE ITEM_ID = 3`); got != 7 {
		t.Errorf("QTY of item 3 = %d, want 7", got)
	}
}

func TestUpdateCellCompositePrimaryKey(t *testing.T) {
	s := newPlainSave(t)
	// Key value 1/2 vs 2/1: the WHERE clause must bind each value to its own
	// column, whatever order the map is iterated in.
	for i := 0; i < 20; i++ {
		if err := s.UpdateCell("tb_slot", map[string]any{"SLOT": 2, "CHAR_ID": 1}, "ITEM", "axe"); err != nil {
			t.Fatal(err)
		}
	}
	_, data, err := s.Rows("tb_slot", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]any{
		{int64(1), int64(1), "sword"},
		{int64(1), int64(2), "axe"},
		{int64(2), int64(1), "bow"},
	}
	if !reflect.DeepEqual(data, want) {
		t.Fatalf("tb_slot =\n %#v\nwant\n %#v", data, want)
	}
}

func TestUpdateCellWithoutPrimaryKey(t *testing.T) {
	s := newPlainSave(t)
	// A table without a primary key is addressed by whatever columns single out
	// one row.
	if err := s.UpdateCell("tb_log", map[string]any{"MSG": "boot"}, "LVL", 9); err != nil {
		t.Fatal(err)
	}
	if got := queryOne[int](t, s, `SELECT LVL FROM tb_log WHERE MSG = 'boot'`); got != 9 {
		t.Errorf("LVL of boot = %d, want 9", got)
	}
}

// The implicit rowid is not a column of the table, so it is not a key column
// either (it would be read as the string 'rowid' on a WITHOUT ROWID table).
// A column the table declares under that name is a column like any other.
func TestUpdateCellRowid(t *testing.T) {
	s := newPlainSave(t)
	before := fixtureDump(t, s)
	for _, alias := range []string{"rowid", "ROWID", "oid", "_rowid_"} {
		if err := s.UpdateCell("tb_log", map[string]any{alias: 2}, "MSG", "second"); err == nil {
			t.Errorf("key column %q: no error", alias)
		}
	}
	if after := fixtureDump(t, s); !reflect.DeepEqual(before, after) {
		t.Fatal("a refused UpdateCell changed the database")
	}

	if _, err := s.Exec(`CREATE TABLE tb_own (rowid TEXT PRIMARY KEY, V TEXT) WITHOUT ROWID`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Exec(`INSERT INTO tb_own VALUES ('a', 'x'), ('b', 'y')`); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateCell("tb_own", map[string]any{"rowid": "b"}, "V", "z"); err != nil {
		t.Fatal(err)
	}
	if got := queryOne[string](t, s, `SELECT group_concat(V) FROM tb_own`); got != "x,z" {
		t.Errorf("tb_own = %q, want x,z", got)
	}
}

func TestUpdateCellErrors(t *testing.T) {
	s := newPlainSave(t)
	before := fixtureDump(t, s)

	cases := []struct {
		name  string
		table string
		pk    map[string]any
		col   string
	}{
		{"nil key", "tb_item", nil, "QTY"},
		{"empty key", "tb_item", map[string]any{}, "QTY"},
		{"no matching row", "tb_item", map[string]any{"ITEM_ID": 999}, "QTY"},
		{"no matching composite row", "tb_slot", map[string]any{"CHAR_ID": 2, "SLOT": 2}, "ITEM"},
		{"unknown table", "tb_missing", map[string]any{"ITEM_ID": 1}, "QTY"},
		{"unknown column", "tb_item", map[string]any{"ITEM_ID": 1}, "NOPE"},
	}
	for _, c := range cases {
		if err := s.UpdateCell(c.table, c.pk, c.col, 99); err == nil {
			t.Errorf("%s: UpdateCell returned no error", c.name)
		}
	}

	if after := fixtureDump(t, s); !reflect.DeepEqual(before, after) {
		t.Fatal("a refused UpdateCell changed the database")
	}
}

// A key that matches several rows is refused and leaves every row as it was
// (issue #10: the rows used to be modified before the error was returned).
func TestUpdateCellAmbiguousKeyChangesNothing(t *testing.T) {
	s := newPlainSave(t)
	before := fixtureDump(t, s)

	if err := s.UpdateCell("tb_log", map[string]any{"MSG": "dup"}, "LVL", 9); err == nil {
		t.Error("key matching two rows of a table without primary key: no error")
	}
	if err := s.UpdateCell("tb_slot", map[string]any{"CHAR_ID": 1}, "ITEM", "x"); err == nil {
		t.Error("partial composite key matching two rows: no error")
	}

	if after := fixtureDump(t, s); !reflect.DeepEqual(before, after) {
		t.Fatalf("a refused UpdateCell changed the database:\n tb_log  %v -> %v\n tb_slot %v -> %v",
			before["tb_log"], after["tb_log"], before["tb_slot"], after["tb_slot"])
	}
}

// A key column that is not a column of the table is refused (issue #10). SQLite
// reads an unknown double-quoted name in a WHERE clause as a string literal, so
// {"BOGUS": "BOGUS"} used to become 'BOGUS' = 'BOGUS' and match every row.
func TestUpdateCellUnknownKeyColumn(t *testing.T) {
	cases := []struct {
		name  string
		table string
		pk    map[string]any
		col   string
	}{
		// tb_seq holds a single row: the call used to succeed and rewrite it.
		{"one-row table", "tb_seq", map[string]any{"BOGUS": "BOGUS"}, "V"},
		// tb_item holds three: the call used to fail after rewriting all of them.
		{"multi-row table", "tb_item", map[string]any{"BOGUS": "BOGUS"}, "NAME"},
		{"next to a real key column", "tb_item", map[string]any{"ITEM_ID": 1, "BOGUS": "BOGUS"}, "NAME"},
		{"column of another table", "tb_item", map[string]any{"SLOT": "SLOT"}, "NAME"},
		{"value that does not match the name", "tb_seq", map[string]any{"BOGUS": 1}, "V"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newPlainSave(t)
			before := fixtureDump(t, s)
			if err := s.UpdateCell(c.table, c.pk, c.col, "pwned"); err == nil {
				t.Error("UpdateCell returned no error")
			}
			if after := fixtureDump(t, s); !reflect.DeepEqual(before, after) {
				t.Errorf("UpdateCell changed the database:\n before %q\n after  %q",
					fmt.Sprint(before[c.table]), fmt.Sprint(after[c.table]))
			}
		})
	}
}

// Column names are matched as SQLite matches them: ignoring ASCII case.
func TestUpdateCellColumnNameCase(t *testing.T) {
	s := newPlainSave(t)
	if err := s.UpdateCell("tb_item", map[string]any{"item_id": 2}, "qty", 42); err != nil {
		t.Fatal(err)
	}
	if got := queryOne[int](t, s, `SELECT QTY FROM tb_item WHERE ITEM_ID = 2`); got != 42 {
		t.Errorf("QTY of item 2 = %d, want 42", got)
	}
}
