package api

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// RecordFilter reserves #<digits> for an exact record ID. Other words are
// literal substrings combined with AND. Columns are fixed SQL from the caller.
// Only add predicates when needed so ordinary page scans stay inexpensive.
func RecordFilter(r *http.Request, idColumn, textColumns string, args *[]any) (string, error) {
	values := r.URL.Query()["q"]
	if len(values) == 0 {
		return "", nil
	}
	q := values[0]
	if len(values) != 1 || !utf8.ValidString(q) || utf8.RuneCountInString(q) > 200 || strings.ContainsRune(q, 0) {
		return "", Fail(400, "invalid_query", "请检查搜索条件")
	}
	var number int64
	var patterns []string
	for _, term := range strings.Fields(q) {
		if digits, ok := strings.CutPrefix(term, "#"); ok && digits != "" && strings.Trim(digits, "0123456789") == "" {
			n, err := strconv.ParseInt(digits, 10, 64)
			if err != nil || n <= 0 || number != 0 && n != number {
				return " AND FALSE", nil
			}
			number = n
		} else {
			patterns = append(patterns, "%"+literalTerm.Replace(term)+"%")
		}
	}
	var filter string
	if number != 0 {
		*args = append(*args, number)
		filter = " AND " + idColumn + "=$" + strconv.Itoa(len(*args))
	}
	if len(patterns) > 0 {
		*args = append(*args, patterns)
		filter += " AND concat_ws(' ', " + idColumn + "::text," + textColumns + ") ILIKE ALL($" + strconv.Itoa(len(*args)) + "::text[])"
	}
	return filter, nil
}

var literalTerm = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
