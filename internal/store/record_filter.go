package store

import "strings"

type RecordFilter struct {
	Query           string
	Directory       string
	State           string
	FromMS, UntilMS int64
}

// conditions is used with expressions declared by the caller. Filter values
// are bound parameters, including literal paths containing SQL wildcards.
func (f RecordFilter) conditions(paths []string, timeColumn string) (string, []any) {
	var args []any
	var clause strings.Builder
	if f.FromMS != 0 {
		clause.WriteString(" AND " + timeColumn + ">=?")
		args = append(args, f.FromMS)
	}
	if f.UntilMS != 0 {
		clause.WriteString(" AND " + timeColumn + "<?")
		args = append(args, f.UntilMS)
	}
	if f.Query != "" {
		matches := make([]string, 0, len(paths))
		for _, name := range paths {
			matches = append(matches, "instr(lower("+name+"),lower(?))>0")
			args = append(args, f.Query)
		}
		clause.WriteString(" AND (" + strings.Join(matches, " OR ") + ")")
	}
	if f.Directory != "" {
		matches := make([]string, 0, len(paths))
		for _, name := range paths {
			matches = append(matches, "("+name+"=? OR instr("+name+",?)=1)")
			args = append(args, f.Directory, f.Directory+"/")
		}
		clause.WriteString(" AND (" + strings.Join(matches, " OR ") + ")")
	}
	return clause.String(), args
}
