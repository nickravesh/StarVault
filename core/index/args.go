package index

import (
	"database/sql"
	"strconv"
)

// args collects named SQL parameters (:p1, :p2, …), so that clauses can be
// assembled in any order without counting question marks.
type args struct {
	list []any
}

func (a *args) add(v any) string {
	name := "p" + strconv.Itoa(len(a.list)+1)
	a.list = append(a.list, sql.Named(name, v))
	return ":" + name
}
