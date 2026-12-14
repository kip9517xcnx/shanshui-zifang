package browseridentity

import (
	_ "embed"
	"encoding/json"
)

//go:embed timezones.json
var timeZoneCatalog []byte

var timeZones map[string]string

func init() {
	if err := json.Unmarshal(timeZoneCatalog, &timeZones); err != nil {
		panic(err)
	}
}

func ValidTimeZone(id string) bool {
	_, ok := timeZones[id]
	return ok
}
