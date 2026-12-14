//go:build windows

package browserpasswords

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	sqliteOK   = 0
	sqliteRow  = 100
	sqliteDone = 101

	sqliteOpenReadOnly  = 0x00000001
	sqliteOpenReadWrite = 0x00000002
	sqliteOpenCreate    = 0x00000004
)

var (
	winsqlite3 = windows.NewLazySystemDLL("winsqlite3.dll")

	procSQLiteOpenV2      = winsqlite3.NewProc("sqlite3_open_v2")
	procSQLiteClose       = winsqlite3.NewProc("sqlite3_close")
	procSQLitePrepareV2   = winsqlite3.NewProc("sqlite3_prepare_v2")
	procSQLiteStep        = winsqlite3.NewProc("sqlite3_step")
	procSQLiteFinalize    = winsqlite3.NewProc("sqlite3_finalize")
	procSQLiteColumnText  = winsqlite3.NewProc("sqlite3_column_text")
	procSQLiteColumnBlob  = winsqlite3.NewProc("sqlite3_column_blob")
	procSQLiteColumnBytes = winsqlite3.NewProc("sqlite3_column_bytes")
	procSQLiteColumnInt64 = winsqlite3.NewProc("sqlite3_column_int64")
	procSQLiteErrmsg      = winsqlite3.NewProc("sqlite3_errmsg")
	procSQLiteFree        = winsqlite3.NewProc("sqlite3_free")
	procSQLiteExec        = winsqlite3.NewProc("sqlite3_exec")
)

type sqliteDB struct {
	handle uintptr
}

func openSQLite(path string, flags int32) (*sqliteDB, error) {
	if err := winsqlite3.Load(); err != nil {
		return nil, fmt.Errorf("winsqlite3 unavailable: %w", err)
	}
	name, err := syscall.BytePtrFromString(path)
	if err != nil {
		return nil, err
	}
	var handle uintptr
	rc, _, _ := procSQLiteOpenV2.Call(
		uintptr(unsafe.Pointer(name)),
		uintptr(unsafe.Pointer(&handle)),
		uintptr(uint32(flags)),
		0,
	)
	runtime.KeepAlive(name)
	if int32(rc) != sqliteOK {
		message := sqliteErrmsg(handle)
		if handle != 0 {
			procSQLiteClose.Call(handle)
		}
		return nil, fmt.Errorf("sqlite open %s: %s (code %d)", path, message, int32(rc))
	}
	return &sqliteDB{handle: handle}, nil
}

func sqliteErrmsg(handle uintptr) string {
	if handle == 0 {
		return "unknown error"
	}
	ptr, _, _ := procSQLiteErrmsg.Call(handle)
	if ptr == 0 {
		return "unknown error"
	}
	return cString(ptr)
}

func cString(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	var length int
	for {
		b := *(*byte)(unsafe.Pointer(ptr + uintptr(length)))
		if b == 0 {
			break
		}
		length++
	}
	return string(unsafe.Slice((*byte)(unsafe.Pointer(ptr)), length))
}

func (db *sqliteDB) Close() error {
	if db == nil || db.handle == 0 {
		return nil
	}
	rc, _, _ := procSQLiteClose.Call(db.handle)
	db.handle = 0
	if int32(rc) != sqliteOK {
		return fmt.Errorf("sqlite close: code %d", int32(rc))
	}
	return nil
}

// queryRows prepares one statement and invokes row for each result row.
func (db *sqliteDB) queryRows(sql string, row func(stmt uintptr) error) error {
	statement, err := syscall.BytePtrFromString(sql)
	if err != nil {
		return err
	}
	var stmt uintptr
	rc, _, _ := procSQLitePrepareV2.Call(
		db.handle,
		uintptr(unsafe.Pointer(statement)),
		uintptr(0xFFFFFFFF), // -1: read until the NUL terminator
		uintptr(unsafe.Pointer(&stmt)),
		0,
	)
	runtime.KeepAlive(statement)
	if int32(rc) != sqliteOK {
		return fmt.Errorf("sqlite prepare: %s (code %d)", sqliteErrmsg(db.handle), int32(rc))
	}
	defer procSQLiteFinalize.Call(stmt)
	for {
		rc, _, _ = procSQLiteStep.Call(stmt)
		switch int32(rc) {
		case sqliteRow:
			if err := row(stmt); err != nil {
				return err
			}
		case sqliteDone:
			return nil
		default:
			return fmt.Errorf("sqlite step: %s (code %d)", sqliteErrmsg(db.handle), int32(rc))
		}
	}
}

func columnText(stmt uintptr, index int32) string {
	ptr, _, _ := procSQLiteColumnText.Call(stmt, uintptr(index))
	if ptr == 0 {
		return ""
	}
	n, _, _ := procSQLiteColumnBytes.Call(stmt, uintptr(index))
	if int32(n) <= 0 {
		return ""
	}
	return string(unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int32(n)))
}

func columnBlob(stmt uintptr, index int32) []byte {
	ptr, _, _ := procSQLiteColumnBlob.Call(stmt, uintptr(index))
	if ptr == 0 {
		return nil
	}
	n, _, _ := procSQLiteColumnBytes.Call(stmt, uintptr(index))
	if int32(n) <= 0 {
		return nil
	}
	out := make([]byte, int32(n))
	copy(out, unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int32(n)))
	return out
}

func columnInt64(stmt uintptr, index int32) int64 {
	value, _, _ := procSQLiteColumnInt64.Call(stmt, uintptr(index))
	return int64(value)
}

// execSQL is used by tests to build a synthetic Login Data database.
func (db *sqliteDB) execSQL(sql string) error {
	statement, err := syscall.BytePtrFromString(sql)
	if err != nil {
		return err
	}
	var errmsg uintptr
	rc, _, _ := procSQLiteExec.Call(
		db.handle,
		uintptr(unsafe.Pointer(statement)),
		0,
		0,
		uintptr(unsafe.Pointer(&errmsg)),
	)
	runtime.KeepAlive(statement)
	if errmsg != 0 {
		message := cString(errmsg)
		procSQLiteFree.Call(errmsg)
		if int32(rc) != sqliteOK {
			return fmt.Errorf("sqlite exec: %s", message)
		}
	}
	if int32(rc) != sqliteOK {
		return fmt.Errorf("sqlite exec: code %d", int32(rc))
	}
	return nil
}
