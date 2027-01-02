package store

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"github.com/wiothemilo-lang/Umagpbot/internal/domain"
)

// Older installations may have their own top-level profile fields. Retain
// them in the transaction only, outside normal command replies and exports.
func (t *Tx) decodeProfile(id, raw string, defaults domain.Profile) (domain.Profile, error) {
	p := defaults
	if !strings.HasPrefix(strings.TrimSpace(raw), "{") || !json.Valid([]byte(raw)) {
		return p, errors.New("hồ sơ SQLite không hợp lệ; chưa thay đổi dữ liệu")
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err == nil {
		delete(t.extraFields, id)
		return p, nil
	}
	// Only pay the cost of a second decode for nonstandard profiles. Reject
	// type mismatches, and never merge old values of known optional fields.
	p = defaults
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return domain.Profile{}, err
	}
	var extra map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &extra); err != nil {
		return domain.Profile{}, err
	}
	// encoding/json accepts case-insensitive spellings. An alias such as
	// "Savings_Goal" must not restore an optional value the user just cleared.
	for key := range extra {
		if _, known := profileFields[strings.ToLower(key)]; known {
			delete(extra, key)
		}
	}
	if len(extra) > 0 {
		if t.extraFields == nil {
			t.extraFields = make(map[string]map[string]json.RawMessage)
		}
		t.extraFields[id] = extra
	} else {
		delete(t.extraFields, id)
	}
	return p, nil
}

var profileFields = func() map[string]struct{} {
	typ := reflect.TypeFor[domain.Profile]()
	fields := make(map[string]struct{}, typ.NumField())
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		fields[strings.ToLower(name)] = struct{}{}
	}
	return fields
}()

func (t *Tx) encodeProfile(id string, p domain.Profile) ([]byte, error) {
	raw, err := json.Marshal(p)
	if err != nil || len(t.extraFields[id]) == 0 {
		return raw, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	for key, value := range t.extraFields[id] {
		fields[key] = value
	}
	return json.Marshal(fields)
}
