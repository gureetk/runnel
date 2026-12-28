// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// Access is the set of libraries a caller may read or write (docs/08-decisions.md, D99).
// Its zero value sees nothing, so a forgotten argument fails closed.
type Access struct {
	all  bool
	libs []int64
}

// AllAccess allows every library, including libraries added later.
// Used for admins, users with all_libraries = 1, background work,
// scans, imports, backups, admin routes and the local admin token.
func AllAccess() Access { return Access{all: true} }

// OnlyLibraries restricts access to the given library ids.
// Passing an empty slice allows no library.
func OnlyLibraries(ids []int64) Access {
	if len(ids) == 0 {
		return Access{}
	}
	cp := slices.Clone(ids)
	slices.Sort(cp)
	cp = slices.Compact(cp)
	return Access{libs: cp}
}

// All reports whether every library is visible.
func (a Access) All() bool { return a.all }

// None reports whether no library is visible.
func (a Access) None() bool { return !a.all && len(a.libs) == 0 }

// Allows reports whether the library id is visible.
func (a Access) Allows(libraryID int64) bool {
	if a.all {
		return true
	}
	_, ok := slices.BinarySearch(a.libs, libraryID)
	return ok
}

// Libraries returns a copy of the allowed library ids, or nil when All() is true.
func (a Access) Libraries() []int64 {
	if a.all {
		return nil
	}
	out := make([]int64, len(a.libs))
	copy(out, a.libs)
	return out
}

// Equal reports whether a and b allow the exact same libraries.
func (a Access) Equal(b Access) bool {
	return a.all == b.all && slices.Equal(a.libs, b.libs)
}

// where returns a SQL predicate restricting col to the allowed libraries,
// or "" when All() is true so query plans for unrestricted callers do not change.
func (a Access) where(col string) string {
	if a.all {
		return ""
	}
	if len(a.libs) == 0 {
		return "0"
	}
	if len(a.libs) == 1 {
		return col + " = " + strconv.FormatInt(a.libs[0], 10)
	}
	var b strings.Builder
	b.WriteString(col)
	b.WriteString(" IN (")
	for i, id := range a.libs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatInt(id, 10))
	}
	b.WriteByte(')')
	return b.String()
}

// and returns " AND <predicate>" when access is restricted, or "" when All() is true.
func (a Access) and(col string) string {
	w := a.where(col)
	if w == "" {
		return ""
	}
	return " AND " + w
}

// accessColumn returns a SQL expression selecting NULL when the user sees all
// libraries (admin or all_libraries = 1) or a JSON array of allowed library ids.
func accessColumn(alias string) string {
	return `CASE WHEN ` + alias + `.is_admin = 1 OR ` + alias + `.all_libraries = 1 THEN NULL ELSE (SELECT json_group_array(library_id) FROM user_libraries WHERE user_id = ` + alias + `.id) END`
}

func parseAccess(raw sql.NullString) (Access, error) {
	if !raw.Valid {
		return AllAccess(), nil
	}
	var ids []int64
	if err := json.Unmarshal([]byte(raw.String), &ids); err != nil {
		return Access{}, err
	}
	return OnlyLibraries(ids), nil
}
