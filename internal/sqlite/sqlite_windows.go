//go:build windows && (amd64 || arm64)

// Package sqlite wraps the SQLite library included with 64-bit Windows.
package sqlite

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

var (
	system32   = filepath.Join(os.Getenv("SystemRoot"), "System32")
	sqliteDLL  = syscall.NewLazyDLL(filepath.Join(system32, "winsqlite3.dll"))
	kernelDLL  = syscall.NewLazyDLL(filepath.Join(system32, "kernel32.dll"))
	open       = sqliteDLL.NewProc("sqlite3_open_v2")
	closeDB    = sqliteDLL.NewProc("sqlite3_close_v2")
	errorText  = sqliteDLL.NewProc("sqlite3_errmsg")
	busy       = sqliteDLL.NewProc("sqlite3_busy_timeout")
	prepare    = sqliteDLL.NewProc("sqlite3_prepare_v2")
	finalize   = sqliteDLL.NewProc("sqlite3_finalize")
	step       = sqliteDLL.NewProc("sqlite3_step")
	bindInt    = sqliteDLL.NewProc("sqlite3_bind_int64")
	bindText   = sqliteDLL.NewProc("sqlite3_bind_text")
	bindBlob   = sqliteDLL.NewProc("sqlite3_bind_blob")
	colCount   = sqliteDLL.NewProc("sqlite3_column_count")
	colType    = sqliteDLL.NewProc("sqlite3_column_type")
	colInt     = sqliteDLL.NewProc("sqlite3_column_int64")
	colText    = sqliteDLL.NewProc("sqlite3_column_text")
	colBlob    = sqliteDLL.NewProc("sqlite3_column_blob")
	colBytes   = sqliteDLL.NewProc("sqlite3_column_bytes")
	lastID     = sqliteDLL.NewProc("sqlite3_last_insert_rowid")
	moveMemory = kernelDLL.NewProc("RtlMoveMemory")
	textLength = kernelDLL.NewProc("lstrlenA")
)

const (
	rowAvailable = 100
	done         = 101
	transient    = ^uintptr(0) // SQLite copies this parameter before its bind call returns.
)

type DB struct {
	mu sync.Mutex
	conn
}

type conn struct {
	handle uintptr
}

// Tx is valid only while the callback passed to Transaction is running.
type Tx struct{ conn }

type Row []any

func (r Row) Int(i int) int     { return r[i].(int) }
func (r Row) Text(i int) string { return r[i].(string) }
func (r Row) Blob(i int) []byte { return r[i].([]byte) }

type Error struct {
	Code    int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("SQLite %d: %s", e.Code, e.Message)
}

func Open(path string) (*DB, error) {
	if err := open.Find(); err != nil {
		return nil, fmt.Errorf("load Windows SQLite: %w", err)
	}
	filename, err := syscall.BytePtrFromString(path)
	if err != nil {
		return nil, err
	}
	db := new(DB)
	const readWriteCreate = 0x02 | 0x04
	result, _, _ := open.Call(uintptr(unsafe.Pointer(filename)),
		uintptr(unsafe.Pointer(&db.handle)), readWriteCreate, 0)
	if result != 0 {
		err := db.resultError(result)
		db.Close()
		return nil, err
	}
	busy.Call(db.handle, 5000)
	if _, err := db.Exec("PRAGMA foreign_keys = ON"); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) Close() {
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.handle != 0 {
		closeDB.Call(db.handle)
		db.handle = 0
	}
}

func (db *DB) Exec(sql string, args ...any) (int, error) {
	db.mu.Lock()
	defer db.mu.Unlock()
	return db.conn.Exec(sql, args...)
}

func (db *DB) Query(sql string, args ...any) ([]Row, error) {
	db.mu.Lock()
	defer db.mu.Unlock()
	return db.conn.Query(sql, args...)
}

func (db *DB) Transaction(run func(Tx) error) error {
	db.mu.Lock()
	defer db.mu.Unlock()
	tx := Tx{db.conn}
	if _, err := tx.Exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer tx.Exec("ROLLBACK")
	if err := run(tx); err != nil {
		return err
	}
	_, err := tx.Exec("COMMIT")
	return err
}

func (c conn) Exec(sql string, args ...any) (int, error) {
	stmt, err := c.statement(sql, args)
	if err != nil {
		return 0, err
	}
	defer finalize.Call(stmt)
	result, _, _ := step.Call(stmt)
	if result != done {
		return 0, c.resultError(result)
	}
	id, _, _ := lastID.Call(c.handle)
	return int(id), nil
}

func (c conn) Query(sql string, args ...any) ([]Row, error) {
	stmt, err := c.statement(sql, args)
	if err != nil {
		return nil, err
	}
	defer finalize.Call(stmt)
	count, _, _ := colCount.Call(stmt)
	var rows []Row
	for {
		result, _, _ := step.Call(stmt)
		switch result {
		case done:
			return rows, nil
		case rowAvailable:
			row := make(Row, count)
			for i := range row {
				row[i] = column(stmt, uintptr(i))
			}
			rows = append(rows, row)
		default:
			return nil, c.resultError(result)
		}
	}
}

func (c conn) statement(sql string, args []any) (uintptr, error) {
	source, err := syscall.BytePtrFromString(sql)
	if err != nil {
		return 0, err
	}
	var stmt uintptr
	result, _, _ := prepare.Call(c.handle, uintptr(unsafe.Pointer(source)),
		uintptr(len(sql)+1), uintptr(unsafe.Pointer(&stmt)), 0)
	if result != 0 {
		return 0, c.resultError(result)
	}
	for i, value := range args {
		position := uintptr(i + 1)
		switch value := value.(type) {
		case int:
			result, _, _ = bindInt.Call(stmt, position, uintptr(value))
		case string:
			buffer := append([]byte(value), 0)
			result, _, _ = bindText.Call(stmt, position,
				uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(value)), transient)
		case []byte:
			var zero byte
			pointer := &zero
			if len(value) > 0 {
				pointer = &value[0]
			}
			result, _, _ = bindBlob.Call(stmt, position,
				uintptr(unsafe.Pointer(pointer)), uintptr(len(value)), transient)
		default:
			finalize.Call(stmt)
			return 0, fmt.Errorf("unsupported SQLite parameter %T", value)
		}
		if result != 0 {
			err := c.resultError(result)
			finalize.Call(stmt)
			return 0, err
		}
	}
	return stmt, nil
}

func column(stmt, index uintptr) any {
	kind, _, _ := colType.Call(stmt, index)
	switch kind {
	case 1: // INTEGER
		value, _, _ := colInt.Call(stmt, index)
		return int(value)
	case 3: // TEXT
		address, _, _ := colText.Call(stmt, index)
		size, _, _ := colBytes.Call(stmt, index)
		return string(copyBytes(address, size))
	case 4: // BLOB
		address, _, _ := colBlob.Call(stmt, index)
		size, _, _ := colBytes.Call(stmt, index)
		return copyBytes(address, size)
	default: // NULL or a type the application does not read
		return nil
	}
}

func copyBytes(address, size uintptr) []byte {
	buffer := make([]byte, size)
	if size > 0 {
		moveMemory.Call(uintptr(unsafe.Pointer(&buffer[0])), address, size)
	}
	return buffer
}

func (c conn) resultError(result uintptr) *Error {
	message := "could not open the database"
	if c.handle != 0 {
		address, _, _ := errorText.Call(c.handle)
		length, _, _ := textLength.Call(address)
		message = string(copyBytes(address, length))
	}
	return &Error{Code: int(result), Message: message}
}
