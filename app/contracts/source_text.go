package contracts

import (
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"
)

// MySQL's latin1 uses the Windows-1252 repertoire, including its C1 mappings.
// This map was characterized directly with CONVERT(... USING utf8mb4) in the
// read-only source database. Original bytes are always archived separately.
var mysqlC1 = [32]rune{0x20ac, 0x81, 0x201a, 0x192, 0x201e, 0x2026, 0x2020, 0x2021, 0x2c6, 0x2030, 0x160, 0x2039, 0x152, 0x8d, 0x17d, 0x8f, 0x90, 0x2018, 0x2019, 0x201c, 0x201d, 0x2022, 0x2013, 0x2014, 0x2dc, 0x2122, 0x161, 0x203a, 0x153, 0x9d, 0x17e, 0x178}

func MySQLText(raw []byte, charset string) (string, error) {
	switch strings.ToLower(charset) {
	case "latin1":
		r := make([]rune, 0, len(raw))
		for _, b := range raw {
			if b >= 0x80 && b <= 0x9f {
				r = append(r, mysqlC1[b-0x80])
			} else {
				r = append(r, rune(b))
			}
		}
		return string(r), nil
	case "utf8", "utf8mb3", "utf8mb4", "ascii", "binary":
		if !utf8.Valid(raw) {
			return "", errors.New("invalid UTF-8 source text")
		}
		return string(raw), nil
	default:
		return "", errors.New("unsupported source character set")
	}
}

// PHP serialization counts bytes before a database connection can transcode
// the enclosing TEXT column. Use the converted value when valid, otherwise the
// independently captured original bytes. Neither representation is rewritten.
func SourceRows(logical, rawHex, charset string) ([]map[string]string, bool, error) {
	rows, e := SerializedRows(logical)
	if e == nil {
		return rows, false, nil
	}
	raw, err := hex.DecodeString(rawHex)
	if err != nil || len(raw) == 0 {
		return nil, false, e
	}
	v, err := DecodePHP(string(raw))
	if err != nil {
		return nil, false, e
	}
	v, err = sourcePHPText(v, charset)
	if err != nil {
		return nil, false, err
	}
	rows, err = serializedRows(v)
	return rows, err == nil, err
}
func OriginalText(raw []byte, charset string) (string, error) {
	if utf8.Valid(raw) {
		return string(raw), nil
	}
	return MySQLText(raw, charset)
}
func sourcePHPText(v any, charset string) (any, error) {
	switch x := v.(type) {
	case string:
		return OriginalText([]byte(x), charset)
	case []any:
		for i, v := range x {
			y, e := sourcePHPText(v, charset)
			if e != nil {
				return nil, e
			}
			x[i] = y
		}
	case map[string]any:
		out := map[string]any{}
		for k, v := range x {
			key, e := OriginalText([]byte(k), charset)
			if e != nil {
				return nil, e
			}
			y, e := sourcePHPText(v, charset)
			if e != nil {
				return nil, e
			}
			if _, found := out[key]; found {
				return nil, errors.New("ambiguous original array key")
			}
			out[key] = y
		}
		return out, nil
	}
	return v, nil
}
