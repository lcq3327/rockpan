package medialib

import (
	"testing"
)

func TestParseVideoFileChineseAndWestern(t *testing.T) {
	p1 := ParseVideoFile("庆余年_第12集_2160p_HDR10_Atmos.mkv", "庆余年", "剧集", "auto")
	if !p1.IsSeries || p1.Season != 1 || p1.Episode != 12 || p1.Title != "庆余年" {
		t.Fatalf("unexpected p1: %+v", p1)
	}
	if len(p1.QualityTags) < 2 || len(p1.AudioTags) < 1 {
		t.Fatalf("expected quality/audio tags in p1: %+v", p1)
	}

	p2 := ParseVideoFile("EP03.1080p.WEB-DL.mkv", "Season 2", "庆余年", "auto")
	if !p2.IsSeries || p2.Season != 2 || p2.Episode != 3 || p2.Title != "庆余年" {
		t.Fatalf("unexpected p2: %+v", p2)
	}

	p3 := ParseVideoFile("Dune.Part.Two.2024.4K.DV.HEVC.TrueHD.mkv", "电影", "", "auto")
	if p3.IsSeries || p3.Year != 2024 || p3.Title != "Dune Part Two" {
		t.Fatalf("unexpected p3: %+v", p3)
	}

	if NaturalCompare("第2集.mp4", "第10集.mp4") >= 0 {
		t.Fatal("expected 第2集 < 第10集")
	}
	if NormalizeTitleKey("庆余年 (2019)") != NormalizeTitleKey("庆余年") {
		t.Fatalf("expected matching normalized key")
	}
}

func TestParseNFOAndMatchArtwork(t *testing.T) {
	rawTV := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`<?xml version="1.0" encoding="UTF-8"?>
<tvshow>
  <title>庆余年</title>
  <originaltitle>Joy of Life</originaltitle>
  <premiered>2019-11-26</premiered>
  <ratings><rating name="tmdb" default="true"><value>8.26</value></rating></ratings>
  <plot>范闲成长故事。</plot>
  <genre>古装</genre><genre>权谋</genre>
  <actor><name>张若昀</name></actor>
</tvshow>
https://example.invalid/trailing-url`)...)

	meta, ok := ParseNFO(rawTV)
	if !ok || meta.Kind != "tvshow" || meta.Title != "庆余年" || meta.Year != 2019 || meta.Rating != 8.3 {
		t.Fatalf("unexpected parsed NFO: ok=%v meta=%+v", ok, meta)
	}
	if len(meta.Genres) != 2 || len(meta.Actors) != 1 {
		t.Fatalf("unexpected genres/actors: %+v", meta)
	}

	oversize := make([]byte, MaxNFOBytes+10)
	if _, ok := ParseNFO(oversize); ok {
		t.Fatal("expected oversize NFO rejection")
	}

	poster, backdrop := MatchArtwork([]DirEntryRef{
		{Name: "season02-poster.jpg", Path: "/show/season02-poster.jpg"},
		{Name: "poster.jpg", Path: "/show/poster.jpg"},
		{Name: "fanart.jpg", Path: "/show/fanart.jpg"},
	}, "ep01", 2)
	if poster != "/show/season02-poster.jpg" || backdrop != "/show/fanart.jpg" {
		t.Fatalf("unexpected artwork match: poster=%q backdrop=%q", poster, backdrop)
	}
}

func TestBuildLibraryCrossDriveMergeAndUpNext(t *testing.T) {
	showNFO := NFOMetadata{Kind: "tvshow", Title: "庆余年", Rating: 8.2, Plot: "权谋剧"}
	idx := BuildLibraryIndex([]ScannedVideoInput{
		{
			SourceID: "s1", DriveID: "d1", DriveLabel: "网盘A",
			DirPath: "/庆余年/Season 1", ParentDir: "Season 1", GrandParentDir: "庆余年",
			VideoPath: "/庆余年/Season 1/S01E01.mkv", FileName: "S01E01.mkv",
			ModTime: 100, ShowPoster: "/庆余年/poster.jpg", ShowBackdrop: "/庆余年/fanart.jpg", ShowNFO: &showNFO,
		},
		{
			SourceID: "s2", DriveID: "d2", DriveLabel: "网盘B",
			DirPath: "/追剧/庆余年/Season 2", ParentDir: "Season 2", GrandParentDir: "庆余年",
			VideoPath: "/追剧/庆余年/Season 2/庆余年.S02E01.4K.mkv", FileName: "庆余年.S02E01.4K.mkv",
			ModTime: 200,
		},
	}, 1000)

	if idx.TotalSeries != 1 || idx.TotalEpisodes != 2 {
		t.Fatalf("expected 1 merged series with 2 episodes, got %+v", idx)
	}
	if len(idx.Items[0].DriveIDs) != 2 || len(idx.Items[0].Seasons) != 2 {
		t.Fatalf("expected cross-drive merge across 2 seasons: %+v", idx.Items[0])
	}

	_, series, cw := EnrichLibraryAndContinueWatching(
		idx,
		nil,
		[]MetaSnapshot{{DriveID: "d1", Path: "/庆余年/Season 1/S01E01.mkv", DurationSec: 2700, Completed: true, UpdatedAt: 500}},
		map[string]string{"d1": "网盘A", "d2": "网盘B"},
	)
	if series[0].WatchedEpisodes != 1 {
		t.Fatalf("expected WatchedEpisodes=1, got %d", series[0].WatchedEpisodes)
	}
	if len(cw) != 1 || !cw[0].IsUpNext || cw[0].DriveID != "d2" || cw[0].EpisodeBadge != "S02E01" {
		t.Fatalf("expected cross-drive Up Next card pointing to d2 S02E01, got %+v", cw)
	}
	if cw[0].PosterPath != "/庆余年/poster.jpg" || cw[0].PosterDriveID != "d1" {
		t.Fatalf("expected Up Next poster bound to source drive d1, got path=%q drive=%q", cw[0].PosterPath, cw[0].PosterDriveID)
	}
	if cw[0].BackdropPath != "/庆余年/fanart.jpg" || cw[0].BackdropDriveID != "d1" {
		t.Fatalf("expected Up Next backdrop bound to source drive d1, got path=%q drive=%q", cw[0].BackdropPath, cw[0].BackdropDriveID)
	}
}

func TestCrossDriveArtworkSourceDriveBinding(t *testing.T) {
	// 剧集海报位于 d1，剧集背景图与第 2 季封面位于 d2
	idx := BuildLibraryIndex([]ScannedVideoInput{
		{
			SourceID: "s1", DriveID: "d1", DriveLabel: "网盘A",
			DirPath: "/三体/Season 1", ParentDir: "Season 1", GrandParentDir: "三体",
			VideoPath: "/三体/Season 1/S01E01.mkv", FileName: "S01E01.mkv",
			ModTime: 100, ShowPoster: "/三体/poster-a.jpg",
		},
		{
			SourceID: "s2", DriveID: "d2", DriveLabel: "网盘B",
			DirPath: "/追剧/三体/Season 2", ParentDir: "Season 2", GrandParentDir: "三体",
			VideoPath: "/追剧/三体/Season 2/S02E01.mkv", FileName: "S02E01.mkv",
			ModTime: 200, SeasonPoster: "/追剧/三体/s2-poster-b.jpg", ShowBackdrop: "/追剧/三体/fanart-b.jpg",
		},
	}, 2000)

	if len(idx.Items) != 1 {
		t.Fatalf("expected 1 merged series, got %d", len(idx.Items))
	}
	ser := idx.Items[0]
	if ser.PosterPath != "/三体/poster-a.jpg" || ser.PosterDriveID != "d1" {
		t.Fatalf("unexpected series poster binding: path=%q drive=%q", ser.PosterPath, ser.PosterDriveID)
	}
	if ser.BackdropPath != "/追剧/三体/fanart-b.jpg" || ser.BackdropDriveID != "d2" {
		t.Fatalf("unexpected series backdrop binding: path=%q drive=%q", ser.BackdropPath, ser.BackdropDriveID)
	}
	if len(ser.Seasons) != 2 {
		t.Fatalf("expected 2 seasons, got %d", len(ser.Seasons))
	}
	s1 := ser.Seasons[0]
	s2 := ser.Seasons[1]
	if s1.PosterPath != "/三体/poster-a.jpg" || s1.PosterDriveID != "d1" {
		t.Fatalf("unexpected season 1 poster binding: path=%q drive=%q", s1.PosterPath, s1.PosterDriveID)
	}
	if s2.PosterPath != "/追剧/三体/s2-poster-b.jpg" || s2.PosterDriveID != "d2" {
		t.Fatalf("unexpected season 2 poster binding: path=%q drive=%q", s2.PosterPath, s2.PosterDriveID)
	}
	if s2.Episodes[0].PosterDriveID != "d2" || s2.Episodes[0].BackdropDriveID != "d2" {
		t.Fatalf("unexpected season 2 ep artwork binding: %+v", s2.Episodes[0])
	}

	// 验证在看断点在 d1 上时，背景图仍准确携带 d2 来源盘 ID
	_, _, cw := EnrichLibraryAndContinueWatching(
		idx,
		[]ResumeSnapshot{{DriveID: "d1", Path: "/三体/Season 1/S01E01.mkv", PositionSec: 120, DurationSec: 2400, UpdatedAt: 300}},
		nil,
		map[string]string{"d1": "网盘A", "d2": "网盘B"},
	)
	if len(cw) != 1 {
		t.Fatalf("expected 1 continue watching item, got %d", len(cw))
	}
	if cw[0].PosterDriveID != "d1" || cw[0].BackdropDriveID != "d2" {
		t.Fatalf("expected cw posterDrive=d1 backdropDrive=d2, got poster=%q(%q) backdrop=%q(%q)",
			cw[0].PosterPath, cw[0].PosterDriveID, cw[0].BackdropPath, cw[0].BackdropDriveID)
	}
}
