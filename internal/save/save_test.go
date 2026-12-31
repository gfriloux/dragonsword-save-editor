package save

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/gfriloux/dragonsword-save-editor/internal/sqlcipher"
)

// TestEditRoundTrip opens a copy of a real save, edits an item quantity, writes
// it back, and verifies the change persists through a fresh decrypt.
func TestEditRoundTrip(t *testing.T) {
	src := os.Getenv("DSA_SAVE")
	if src == "" {
		t.Skip("set DSA_SAVE to a real .db to run this test")
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir() + "/save.db"
	if err := os.WriteFile(work, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	s, err := Open(work, "")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	tables, err := s.Tables()
	if err != nil || len(tables) == 0 {
		t.Fatalf("tables: %v (%d)", err, len(tables))
	}

	const sentinel = 12345
	if _, err := s.Exec(`UPDATE tb_stackable_item SET STACK_CNT=? WHERE ITEM_CID=1000501`, sentinel); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := s.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	s.Close()

	s2, err := Open(work, "")
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	var got int
	if err := s2.DB().QueryRow(`SELECT STACK_CNT FROM tb_stackable_item WHERE ITEM_CID=1000501`).Scan(&got); err != nil {
		t.Fatalf("scan: %v", err)
	}
	if got != sentinel {
		t.Fatalf("STACK_CNT = %d, want %d", got, sentinel)
	}

	if out := os.Getenv("DSA_OUT"); out != "" {
		raw2, _ := os.ReadFile(work)
		os.WriteFile(out, raw2, 0o644)
	}
}

// newEncryptedFixture writes a synthetic SQLCipher-format database (the made-up
// schema of query_test.go, encrypted by the package's own sqlcipher.Encrypt)
// and returns its path, so Open/Save can be exercised without a real save.
//
// SQLCipher keeps 80 reserved bytes at the end of every page (IV + HMAC), and
// Encrypt overwrites them. A stock SQLite database reserves none, and the
// reserved size cannot be set through SQL, so the fixture starts from an empty
// one-page database whose header is patched to reserve 80 bytes; every page
// SQLite then adds honours it.
func newEncryptedFixture(t *testing.T, passphrase string, salt []byte) string {
	t.Helper()
	dir := t.TempDir()
	plainPath := filepath.Join(dir, "plain.db")

	exec := func(dsn string, queries ...string) {
		t.Helper()
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for _, q := range queries {
			if _, err := db.Exec(q); err != nil {
				t.Fatalf("fixture %q: %v", q, err)
			}
		}
	}

	// 1. An empty database: one page, holding only the header and an empty
	//    sqlite_master root.
	exec("file:"+plainPath+"?_pragma=page_size(4096)", "PRAGMA user_version = 1")
	raw, err := os.ReadFile(plainPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != sqlcipher.PageSize {
		t.Fatalf("empty fixture is %d bytes, want one %d-byte page", len(raw), sqlcipher.PageSize)
	}
	// 2. Reserve 80 bytes per page: header byte 20, and the start of the (empty)
	//    cell content area of the root page moves to the end of the usable space.
	raw[20] = sqlcipher.Reserve
	binary.BigEndian.PutUint16(raw[105:107], sqlcipher.PageSize-sqlcipher.Reserve)
	if err := os.WriteFile(plainPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	// 3. Fill it.
	exec("file:"+plainPath, fixtureSchema...)

	plain, err := os.ReadFile(plainPath)
	if err != nil {
		t.Fatal(err)
	}
	if plain[20] != sqlcipher.Reserve {
		t.Fatalf("fixture reserves %d bytes per page, want %d", plain[20], sqlcipher.Reserve)
	}
	enc, err := sqlcipher.Encrypt(plain, passphrase, salt)
	if err != nil {
		t.Fatalf("encrypt fixture: %v", err)
	}
	path := filepath.Join(dir, "6144_Slot1.db")
	if err := os.WriteFile(path, enc, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func globCount(t *testing.T, pattern string) int {
	t.Helper()
	m, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	return len(m)
}

// TestSyntheticRoundTrip is the DSA_SAVE-free counterpart of TestEditRoundTrip:
// open an encrypted database, edit it, write it back, reopen it. It covers the
// save-package plumbing around the codec: temp plaintext file, checkpoint,
// one-time backup, atomic write, salt reuse, cleanup on Close.
func TestSyntheticRoundTrip(t *testing.T) {
	salt := bytes.Repeat([]byte{0xa5}, sqlcipher.SaltSize)
	path := newEncryptedFixture(t, sqlcipher.Passphrase, salt)
	dir := filepath.Dir(path)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	s, err := Open(path, "")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if s.Path() != path {
		t.Errorf("Path() = %q, want %q", s.Path(), path)
	}
	if !strings.HasPrefix(s.BackupPath(), path) {
		t.Errorf("BackupPath() = %q, want it next to %q", s.BackupPath(), path)
	}
	tmp := s.tmp
	if _, err := os.Stat(tmp); err != nil {
		t.Fatalf("temporary plaintext file: %v", err)
	}
	tables, err := s.Tables()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"tb_item", "tb_log", "tb_many", "tb_seq", "tb_slot"}; !reflect.DeepEqual(tables, want) {
		t.Fatalf("Tables() = %v, want %v", tables, want)
	}

	// Opening and editing never touch the encrypted file; only Save does.
	if err := s.UpdateCell("tb_item", map[string]any{"ITEM_ID": 1}, "QTY", 12345); err != nil {
		t.Fatalf("update: %v", err)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, original) {
		t.Fatal("the encrypted file changed before Save")
	}
	if n := globCount(t, path+".*.bak"); n != 0 {
		t.Fatalf("%d backup(s) before Save, want 0", n)
	}

	if err := s.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	baks, _ := filepath.Glob(path + ".*.bak")
	if len(baks) != 1 {
		t.Fatalf("%d backup(s) after the first Save, want 1", len(baks))
	}
	if bak, _ := os.ReadFile(baks[0]); !bytes.Equal(bak, original) {
		t.Fatal("the backup is not a copy of the original file")
	}
	if n := globCount(t, filepath.Join(dir, ".dsa-write-*")); n != 0 {
		t.Fatalf("atomic write left %d temporary file(s) behind", n)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(written, original) {
		t.Fatal("Save did not rewrite the encrypted file")
	}
	if !bytes.Equal(written[:sqlcipher.SaltSize], salt) {
		t.Fatal("Save did not reuse the original salt")
	}
	if len(written)%sqlcipher.PageSize != 0 {
		t.Fatalf("written file is %d bytes, not a multiple of the page size", len(written))
	}
	if bytes.Contains(written, []byte("tb_item")) || bytes.Contains(written, []byte("potion")) {
		t.Fatal("the written file contains plaintext")
	}

	// A second Save of the same session grows the database by several pages and
	// must not overwrite or duplicate the backup of the original.
	if _, err := s.Exec(`INSERT INTO tb_log (MSG, LVL)
		WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM c WHERE n < 2000)
		SELECT 'filler line number ' || n, n FROM c`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := s.Save(); err != nil {
		t.Fatalf("second save: %v", err)
	}
	if n := globCount(t, path+".*.bak"); n != 1 {
		t.Fatalf("%d backup(s) after the second Save, want 1", n)
	}
	if bak, _ := os.ReadFile(baks[0]); !bytes.Equal(bak, original) {
		t.Fatal("the second Save altered the backup of the original")
	}
	grown, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(grown) <= len(written) {
		t.Fatalf("file did not grow: %d -> %d bytes", len(written), len(grown))
	}

	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("temporary plaintext file still there after Close (stat: %v)", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}

	s2, err := Open(path, "")
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	var check string
	if err := s2.DB().QueryRow(`PRAGMA integrity_check`).Scan(&check); err != nil || check != "ok" {
		t.Fatalf("integrity_check = %q, %v", check, err)
	}
	var qty int
	if err := s2.DB().QueryRow(`SELECT QTY FROM tb_item WHERE ITEM_ID = 1`).Scan(&qty); err != nil {
		t.Fatal(err)
	}
	if qty != 12345 {
		t.Fatalf("QTY = %d after reopen, want 12345", qty)
	}
	if n, err := s2.RowCount("tb_log"); err != nil || n != 2003 {
		t.Fatalf("RowCount(tb_log) = %d, %v after reopen, want 2003", n, err)
	}
	// What was not edited is intact.
	_, slots, err := s2.Rows("tb_slot", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := [][]any{
		{int64(1), int64(1), "sword"}, {int64(1), int64(2), "shield"}, {int64(2), int64(1), "bow"},
	}; !reflect.DeepEqual(slots, want) {
		t.Fatalf("tb_slot after reopen = %#v", slots)
	}
}

// An edit that is not saved never reaches the encrypted file.
func TestCloseWithoutSaveDiscardsEdits(t *testing.T) {
	path := newEncryptedFixture(t, sqlcipher.Passphrase, bytes.Repeat([]byte{0x11}, sqlcipher.SaltSize))
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, "")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := s.UpdateCell("tb_item", map[string]any{"ITEM_ID": 1}, "QTY", 777); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	now, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(now, original) {
		t.Fatal("the encrypted file changed without Save")
	}
	if n := globCount(t, path+".*.bak"); n != 0 {
		t.Fatalf("%d backup(s) without Save, want 0", n)
	}
}

// When the checkpoint before the write-back fails, Save stops there: no backup,
// and the encrypted file is left as it was (issue #12: the error used to be
// dropped and Save went on). A closed handle is the way to make it fail.
func TestSaveStopsOnCheckpointError(t *testing.T) {
	path := newEncryptedFixture(t, sqlcipher.Passphrase, bytes.Repeat([]byte{0x55}, sqlcipher.SaltSize))
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, "")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}

	if err := s.Save(); err == nil {
		t.Error("Save on an unusable database returned no error")
	}
	now, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(now, original) {
		t.Error("the encrypted file was rewritten")
	}
	if n := globCount(t, path+".*.bak"); n != 0 {
		t.Errorf("%d backup(s) made, want 0", n)
	}
}

func TestOpenErrors(t *testing.T) {
	dir := t.TempDir()
	tmpBefore := globCount(t, filepath.Join(os.TempDir(), "dsa-save-*.db"))

	if _, err := Open(filepath.Join(dir, "missing.db"), ""); err == nil {
		t.Error("Open of a missing file returned no error")
	}

	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := Open(write("empty.db", nil), ""); err == nil {
		t.Error("Open of an empty file returned no error")
	}
	if _, err := Open(write("short.db", make([]byte, 100)), ""); err == nil {
		t.Error("Open of a file smaller than a page returned no error")
	}
	// Right size, but not something our key decrypts: the per-page HMAC refuses it.
	if _, err := Open(write("garbage.db", make([]byte, 2*sqlcipher.PageSize)), ""); err == nil {
		t.Error("Open of a garbage file returned no error")
	}

	// Wrong passphrase on an otherwise valid file.
	path := newEncryptedFixture(t, sqlcipher.Passphrase, bytes.Repeat([]byte{0x22}, sqlcipher.SaltSize))
	if _, err := Open(path, "not the passphrase"); err == nil {
		t.Error("Open with a wrong passphrase returned no error")
	}

	// A failed Open leaves no plaintext temp file behind. Compared as a count so
	// that an editor running on this machine does not disturb the test.
	if after := globCount(t, filepath.Join(os.TempDir(), "dsa-save-*.db")); after > tmpBefore {
		t.Errorf("failed Opens left %d temporary file(s) behind", after-tmpBefore)
	}
}

func TestAtomicWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.db")

	if err := atomicWrite(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(path, []byte("second, longer")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "second, longer" {
		t.Fatalf("content = %q", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("%d entries in the directory, want only the target", len(entries))
	}

	// A target whose directory does not exist fails without creating anything.
	if err := atomicWrite(filepath.Join(dir, "nope", "out.db"), []byte("x")); err == nil {
		t.Error("atomicWrite into a missing directory returned no error")
	}
}

// A save opened with a passphrase of its own is written back with that
// passphrase, not with the game's constant (issue #11).
func TestSaveKeepsCustomPassphrase(t *testing.T) {
	const passphrase = "not the game's passphrase"
	path := newEncryptedFixture(t, passphrase, bytes.Repeat([]byte{0x33}, sqlcipher.SaltSize))

	s, err := Open(path, passphrase)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := s.UpdateCell("tb_item", map[string]any{"ITEM_ID": 1}, "QTY", 4321); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	if s3, err := Open(path, ""); err == nil {
		s3.Close()
		t.Error("the written file opens with the game's passphrase")
	}
	s2, err := Open(path, passphrase)
	if err != nil {
		t.Fatalf("reopen with the passphrase it was opened with: %v", err)
	}
	defer s2.Close()
	var qty int
	if err := s2.DB().QueryRow(`SELECT QTY FROM tb_item WHERE ITEM_ID = 1`).Scan(&qty); err != nil {
		t.Fatal(err)
	}
	if qty != 4321 {
		t.Fatalf("QTY = %d after reopen, want 4321", qty)
	}
}

// Replacing a file keeps its permission bits (issue #11: the temporary file's
// 0600 used to replace them).
func TestAtomicWriteKeepsMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not meaningful on Windows")
	}
	dir := t.TempDir()
	for _, mode := range []os.FileMode{0o644, 0o600, 0o664, 0o444} {
		path := filepath.Join(dir, fmt.Sprintf("out-%o.db", mode))
		if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		// Chmod, because WriteFile's mode goes through the umask.
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if err := atomicWrite(path, []byte("new")); err != nil {
			t.Fatalf("mode %o: %v", mode, err)
		}
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := st.Mode().Perm(); got != mode {
			t.Errorf("mode after atomicWrite = %o, want %o", got, mode)
		}
		if got, _ := os.ReadFile(path); string(got) != "new" {
			t.Errorf("mode %o: content = %q", mode, got)
		}
	}
}

// The same through Save, on an encrypted file.
func TestSaveKeepsFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not meaningful on Windows")
	}
	path := newEncryptedFixture(t, sqlcipher.Passphrase, bytes.Repeat([]byte{0x44}, sqlcipher.SaltSize))
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, "")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()
	if err := s.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got != 0o644 {
		t.Errorf("mode after Save = %o, want 644", got)
	}
}
