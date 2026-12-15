package template_filters

import (
	"github.com/flosch/pongo2/v8"
	"time"
)

//goland:noinspection GoUnusedParameter
func filterDateTime(in *pongo2.Value, param *pongo2.Value) (*pongo2.Value, error) {
	t, isTime := in.Interface().(*time.Time)
	if !isTime || t == nil {
		return pongo2.AsValue(""), nil
	}
	return pongo2.AsValue(t.Format("2006-01-02T15:04")), nil
}
