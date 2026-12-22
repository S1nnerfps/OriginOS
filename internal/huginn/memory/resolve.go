package memory

import "errors"

type Request struct {
	Project     string
	Category    string
	Explicit    map[Field]string
	Defaults    map[Field]string
	PauseMemory bool
}

type Origin string

const (
	FromRequest Origin = "request"
	FromMemory  Origin = "memory"
	FromDefault Origin = "default"
)

type Selection struct {
	Value    string
	Origin   Origin
	Memories []Record
}

type Resolution struct {
	Values    map[Field]Selection
	Conflicts map[Field][]Record
}

// Resolve fills unspecified window fields without writing preference records.
// A project and a category have equal priority. When both specify different
// values, the field is omitted from Values and returned in Conflicts.
func (s *Store) Resolve(request Request) (Resolution, error) {
	for _, name := range []string{request.Project, request.Category} {
		if name != "" && !validText(name, 80) {
			return Resolution{}, errors.New("invalid project or window category")
		}
	}
	for _, values := range []map[Field]string{request.Explicit, request.Defaults} {
		for field, value := range values {
			if !validField(field) || !validText(value, 256) {
				return Resolution{}, errors.New("invalid window style field or value")
			}
		}
	}
	var records []Record
	if !request.PauseMemory {
		var err error
		records, err = s.Records()
		if err != nil {
			return Resolution{}, err
		}
	}

	index := make(map[recordKey]Record, len(records))
	for _, record := range records {
		index[recordKey{record.Scope, record.Field}] = record
	}
	result := Resolution{
		Values:    make(map[Field]Selection),
		Conflicts: make(map[Field][]Record),
	}
	project := Scope{Kind: Project, Name: request.Project}
	category := Scope{Kind: Category, Name: request.Category}
	global := Scope{Kind: Global}
	for _, field := range [...]Field{Theme, Palette, Font, Density, Border} {
		if value, ok := request.Explicit[field]; ok {
			result.Values[field] = Selection{Value: value, Origin: FromRequest}
			continue
		}
		var matched []Record
		for _, scope := range []Scope{project, category} {
			if record, ok := index[recordKey{scope, field}]; ok {
				matched = append(matched, record)
			}
		}
		switch {
		case len(matched) == 2 && matched[0].Value != matched[1].Value:
			result.Conflicts[field] = matched
		case len(matched) > 0:
			result.Values[field] = Selection{Value: matched[0].Value, Origin: FromMemory, Memories: matched}
		default:
			if record, ok := index[recordKey{global, field}]; ok {
				result.Values[field] = Selection{Value: record.Value, Origin: FromMemory, Memories: []Record{record}}
			} else if value, ok := request.Defaults[field]; ok {
				result.Values[field] = Selection{Value: value, Origin: FromDefault}
			}
		}
	}
	return result, nil
}
