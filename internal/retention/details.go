package retention

import "encoding/json"

// ParseDetails достаёт счётчики deleted из записи журнала; неизвестные ключи отбрасываются
// (метка kind — только из закрытого набора Kinds).
func ParseDetails(b []byte) (Result, error) {
	var d struct {
		Deleted map[string]int64 `json:"deleted"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	res := Result{}
	for _, k := range Kinds {
		res[k] = d.Deleted[k]
	}
	return res, nil
}
