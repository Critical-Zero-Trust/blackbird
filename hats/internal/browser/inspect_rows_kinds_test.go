package browser

import (
	"reflect"
	"testing"
)

// Inspect ignores the error of json.Marshal on its data rows, because a struct of
// strings and ints cannot fail to marshal. This test keeps the rows that way: a field
// of another kind (a float can be NaN, a map or channel can fail) must make the
// marshal error handled again. Control: a struct with a float field is refused.
func TestInspectRowsHoldOnlyStringsAndInts(t *testing.T) {
	plain := func(v any) (bool, string) {
		ty := reflect.TypeOf(v)
		for i := 0; i < ty.NumField(); i++ {
			if k := ty.Field(i).Type.Kind(); k != reflect.String && k != reflect.Int {
				return false, ty.Field(i).Name + " is " + k.String()
			}
		}
		return true, ""
	}
	for _, v := range []any{DomainStat{}, OriginStat{}} {
		if ok, why := plain(v); !ok {
			t.Errorf("%T: %s; handle the json.Marshal error in Inspect again", v, why)
		}
	}
	if ok, _ := plain(struct {
		Name  string
		Score float64
	}{}); ok {
		t.Fatal("control: a struct with a float field passed")
	}
}
