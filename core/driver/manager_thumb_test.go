package driver

import (
	"testing"
	"time"

	"github.com/OpenListTeam/OpenList/v4/rockpanfacade"
)

type fakeThumbObj struct {
	rockpanfacade.Object
	thumb string
}

func (f *fakeThumbObj) Thumb() string { return f.thumb }

type fakeWrapObj struct {
	rockpanfacade.Obj
}

func (w *fakeWrapObj) Unwrap() rockpanfacade.Obj { return w.Obj }

type fakeSelfLoopObj struct {
	rockpanfacade.Object
}

func (l *fakeSelfLoopObj) Unwrap() rockpanfacade.Obj { return l }

func TestExtractNativeThumbAndToEntry(t *testing.T) {
	now := time.Unix(1735000000, 0)
	direct := &fakeThumbObj{
		Object: rockpanfacade.Object{
			ID:       "1",
			Name:     "clip.mp4",
			Size:     1024,
			Modified: now,
		},
		thumb: "https://cdn.example.com/clip.jpg",
	}
	ent := toEntry(direct, "/clip.mp4")
	if ent.ThumbURL != "https://cdn.example.com/clip.jpg" {
		t.Fatalf("期望提取直接 ThumbURL，实际=%q", ent.ThumbURL)
	}

	wrapped := &fakeWrapObj{Obj: &fakeWrapObj{Obj: direct}}
	if got := extractNativeThumb(wrapped); got != "https://cdn.example.com/clip.jpg" {
		t.Fatalf("期望递归解包提取 ThumbURL，实际=%q", got)
	}

	dirObj := &fakeThumbObj{
		Object: rockpanfacade.Object{
			ID:       "2",
			Name:     "Movies",
			IsFolder: true,
		},
		thumb: "https://cdn.example.com/folder.jpg",
	}
	if got := extractNativeThumb(dirObj); got != "" {
		t.Fatalf("目录不应提取 ThumbURL，实际=%q", got)
	}

	loopObj := &fakeSelfLoopObj{
		Object: rockpanfacade.Object{ID: "3", Name: "loop.mp4"},
	}
	if got := extractNativeThumb(loopObj); got != "" {
		t.Fatalf("自引用 Unwrap 不应死循环或返回非空值，实际=%q", got)
	}
}
