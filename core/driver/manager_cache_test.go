package driver

import (
	"testing"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
)

func TestManagedDriverInvalidatePathCache(t *testing.T) {
	d := &managedDriver{
		objCache: map[string]rockpanfacade.Obj{
			"/":              nil,
			"/alpha":         nil,
			"/alpha/child":   nil,
			"/alpha-sibling": nil,
			"/beta":          nil,
		},
	}

	var _ PathCacheInvalidator = d

	d.InvalidatePathCache("/alpha")

	if _, ok := d.objCache["/alpha"]; ok {
		t.Fatalf("expected /alpha removed from objCache")
	}
	if _, ok := d.objCache["/alpha/child"]; ok {
		t.Fatalf("expected /alpha/child removed from objCache")
	}
	if _, ok := d.objCache["/alpha-sibling"]; !ok {
		t.Fatalf("expected /alpha-sibling preserved in objCache")
	}
	if _, ok := d.objCache["/beta"]; !ok {
		t.Fatalf("expected /beta preserved in objCache")
	}
}
