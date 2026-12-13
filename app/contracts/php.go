// Package contracts contains DOA agreement calculations and historical decoders.
package contracts

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// DecodePHP accepts only scalar/array data. Objects, references and executable
// PHP values are rejected. Byte lengths (not rune counts) follow PHP's format.
func DecodePHP(input string) (any, error) {
	if len(input) > 16<<20 {
		return nil, errors.New("serialized agreement exceeds limit")
	}
	p := phpParser{s: input}
	v, e := p.value(0)
	if e == nil && p.i != len(input) {
		e = errors.New("trailing serialized data")
	}
	return v, e
}

type phpParser struct {
	s    string
	i, n int
}

func (p *phpParser) take(s string) error {
	if !strings.HasPrefix(p.s[p.i:], s) {
		return errors.New("invalid serialized agreement")
	}
	p.i += len(s)
	return nil
}
func (p *phpParser) until(c byte) (string, error) {
	j := strings.IndexByte(p.s[p.i:], c)
	if j < 0 || j > 100 {
		return "", errors.New("invalid serialized token")
	}
	v := p.s[p.i : p.i+j]
	p.i += j + 1
	return v, nil
}
func (p *phpParser) value(depth int) (any, error) {
	p.n++
	if depth > 32 || p.n > 500000 || p.i >= len(p.s) {
		return nil, errors.New("serialized agreement nesting or item limit")
	}
	t := p.s[p.i]
	p.i++
	if t == 'N' {
		return nil, p.take(";")
	}
	if e := p.take(":"); e != nil {
		return nil, e
	}
	switch t {
	case 's':
		n, e := p.until(':')
		if e != nil {
			return nil, e
		}
		size, e := strconv.Atoi(n)
		if e != nil || size < 0 || size > len(p.s)-p.i-3 {
			return nil, errors.New("invalid serialized string length")
		}
		if e = p.take("\""); e != nil {
			return nil, e
		}
		v := p.s[p.i : p.i+size]
		p.i += size
		return v, p.take("\";")
	case 'i', 'd', 'b':
		n, e := p.until(';')
		if e != nil {
			return nil, e
		}
		if t == 'b' {
			if n != "0" && n != "1" {
				return nil, errors.New("invalid bool")
			}
			return n == "1", nil
		}
		if t == 'i' {
			if _, e = strconv.ParseInt(n, 10, 64); e != nil {
				return nil, e
			}
		} else {
			if !decimalPattern.MatchString(n) {
				return nil, errors.New("non-finite or invalid numeric value")
			}
		}
		return json.Number(n), nil
	case 'a':
		n, e := p.until(':')
		if e != nil {
			return nil, e
		}
		size, e := strconv.Atoi(n)
		if e != nil || size < 0 || size > 100000 {
			return nil, errors.New("invalid serialized array length")
		}
		if e = p.take("{"); e != nil {
			return nil, e
		}
		pairs := make([]pair, 0, size)
		for j := 0; j < size; j++ {
			k, e := p.value(depth + 1)
			if e != nil {
				return nil, e
			}
			if _, ok := k.(string); !ok {
				if _, ok = k.(json.Number); !ok {
					return nil, errors.New("invalid array key")
				}
			}
			v, e := p.value(depth + 1)
			if e != nil {
				return nil, e
			}
			pairs = append(pairs, pair{fmt.Sprint(k), v})
		}
		if e = p.take("}"); e != nil {
			return nil, e
		}
		seq := true
		for j, v := range pairs {
			if v.k != strconv.Itoa(j) {
				seq = false
				break
			}
		}
		if seq {
			a := make([]any, 0, size)
			for _, v := range pairs {
				a = append(a, v.v)
			}
			return a, nil
		}
		m := map[string]any{}
		for _, v := range pairs {
			if _, ok := m[v.k]; ok {
				return nil, errors.New("duplicate serialized array key")
			}
			m[v.k] = v.v
		}
		return m, nil
	default:
		return nil, errors.New("unsupported serialized value; raw source retained")
	}
}

type pair struct {
	k string
	v any
}

func SerializedRows(s string) ([]map[string]string, error) {
	if s == "" {
		return []map[string]string{}, nil
	}
	v, e := DecodePHP(s)
	if e != nil {
		return nil, e
	}
	return serializedRows(v)
}
func serializedRows(v any) ([]map[string]string, error) {
	a, ok := v.([]any)
	if !ok {
		if m, yes := v.(map[string]any); yes {
			a = make([]any, 0, len(m))
			for i := 0; i < len(m); i++ {
				v, found := m[strconv.Itoa(i)]
				if !found {
					return nil, errors.New("nonsequential historical rows")
				}
				a = append(a, v)
			}
		} else {
			return nil, errors.New("historical rows are not an array")
		}
	}
	out := make([]map[string]string, 0, len(a))
	for _, r := range a {
		m, ok := r.(map[string]any)
		if !ok {
			return nil, errors.New("historical row is not a map")
		}
		row := map[string]string{}
		for k, v := range m {
			switch val := v.(type) {
			case string:
				row[k] = val
			case json.Number:
				row[k] = val.String()
			case bool:
				if val {
					row[k] = "1"
				} else {
					row[k] = "0"
				}
			case nil:
				row[k] = ""
			default:
				b, _ := json.Marshal(val)
				row[k] = string(b)
			}
		}
		out = append(out, row)
	}
	return out, nil
}
