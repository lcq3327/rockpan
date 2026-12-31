package io.rockpan.tv

import io.rockpan.app.data.model.DriveCryptDto
import io.rockpan.app.data.model.DriveEntityDto
import io.rockpan.app.data.model.DriveFileEntryDto
import io.rockpan.app.data.model.DriveSubtitleTrackDto
import io.rockpan.app.data.model.MediaContinueWatchingDto
import io.rockpan.app.data.model.MediaLibraryEpisodeDto
import io.rockpan.app.data.model.MediaLibraryItemDto
import io.rockpan.app.data.model.MediaLibrarySeasonDto
import io.rockpan.app.data.model.QuickAccessItemDto
import io.rockpan.app.data.model.RecentMediaProgressItemDto
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class TvHelpersTest {

    @Test
    fun `always hides encrypted items and filters video-only cleanly`() {
        val raw = listOf(
            DriveFileEntryDto(name = "secret_dir", path = "/secret_dir", isDir = true, inCryptScope = true),
            DriveFileEntryDto(name = "secret.mp4", path = "/secret.mp4", isDir = false, category = "video", inCryptScope = true),
            DriveFileEntryDto(name = "notes.txt", path = "/notes.txt", isDir = false, category = "text"),
            DriveFileEntryDto(name = "Z_Movie.mkv", path = "/Z_Movie.mkv", isDir = false, category = "video"),
            DriveFileEntryDto(name = "A_Dir", path = "/A_Dir", isDir = true),
            DriveFileEntryDto(name = "B_Show.mp4", path = "/B_Show.mp4", isDir = false, category = "video")
        )

        val videoOnly = filterTvBrowserEntries(raw, videoOnly = true)
        assertEquals(listOf("A_Dir", "B_Show.mp4", "Z_Movie.mkv"), videoOnly.map { it.name })

        val showAll = filterTvBrowserEntries(raw, videoOnly = false)
        assertEquals(listOf("A_Dir", "B_Show.mp4", "notes.txt", "Z_Movie.mkv"), showAll.map { it.name })

        val siblings = collectTvSiblingVideos(raw)
        assertEquals(listOf("B_Show.mp4", "Z_Movie.mkv"), siblings.map { it.name })
    }

    @Test
    fun `sorts episodes in natural order`() {
        val cnEpisodes = listOf(
            DriveFileEntryDto(name = "第10集.mp4", path = "/第10集.mp4", category = "video"),
            DriveFileEntryDto(name = "第2集.mp4", path = "/第2集.mp4", category = "video"),
            DriveFileEntryDto(name = "第1集.mp4", path = "/第1集.mp4", category = "video")
        )
        assertEquals(
            listOf("第1集.mp4", "第2集.mp4", "第10集.mp4"),
            collectTvSiblingVideos(cnEpisodes).map { it.name }
        )

        val seEpisodes = listOf(
            DriveFileEntryDto(name = "Show.S01E10.mkv", path = "/Show.S01E10.mkv", category = "video"),
            DriveFileEntryDto(name = "Show.S01E2.mkv", path = "/Show.S01E2.mkv", category = "video"),
            DriveFileEntryDto(name = "Show.S01E1.mkv", path = "/Show.S01E1.mkv", category = "video")
        )
        assertEquals(
            listOf("Show.S01E1.mkv", "Show.S01E2.mkv", "Show.S01E10.mkv"),
            collectTvSiblingVideos(seEpisodes).map { it.name }
        )
        assertTrue(naturalCompare("ep2", "ep10") < 0)
        assertTrue(naturalCompare("ep10", "ep2") > 0)
    }

    @Test
    fun `parses video title episode badge and quality tags`() {
        val p1 = parseTvVideoTitle("Dune.Part.Two.S01E05.2160p.HDR10.HEVC.mkv")
        assertEquals("S01E05", p1.episodeBadge)
        assertEquals(listOf("4K", "HDR", "HEVC"), p1.qualityTags)
        assertTrue(p1.displayTitle.contains("Dune Part Two"))

        val p2 = parseTvVideoTitle("庆余年_第12集_1080p_60fps.mp4")
        assertEquals("第12集", p2.episodeBadge)
        assertEquals(listOf("1080p", "60fps"), p2.qualityTags)
        assertTrue(p2.displayTitle.contains("庆余年"))
    }

    @Test
    fun `matches poster by priority and skips encrypted images`() {
        val video = DriveFileEntryDto(name = "ep01.mkv", path = "/show/ep01.mkv", category = "video")
        val siblings = listOf(
            DriveFileEntryDto(name = "ep01.jpg", path = "/show/ep01.jpg", category = "image", inCryptScope = true),
            DriveFileEntryDto(name = "ep01-poster.png", path = "/show/ep01-poster.png", category = "image"),
            DriveFileEntryDto(name = "poster.jpg", path = "/show/poster.jpg", category = "image"),
            DriveFileEntryDto(name = "other.jpg", path = "/show/other.jpg", category = "image")
        )
        // 加密同名图必须跳过，命中 -poster
        assertEquals("/show/ep01-poster.png", findTvPosterForVideo(video, siblings)?.path)

        // 无同名图时回退目录级 poster.jpg
        val noExact = listOf(
            DriveFileEntryDto(name = "poster.jpg", path = "/show/poster.jpg", category = "image"),
            DriveFileEntryDto(name = "other.jpg", path = "/show/other.jpg", category = "image")
        )
        assertEquals("/show/poster.jpg", findTvPosterForVideo(video, noExact)?.path)

        // 无常规封面但目录只有 1 张非加密图时复用该图
        val singleImg = listOf(
            DriveFileEntryDto(name = "cover_art_123.webp", path = "/show/cover_art_123.webp", category = "image")
        )
        assertEquals("/show/cover_art_123.webp", findTvPosterForVideo(video, singleImg)?.path)

        // 多张普通图片且无命名匹配时返回 null，避免乱配海报
        val ambiguous = listOf(
            DriveFileEntryDto(name = "a.jpg", path = "/show/a.jpg", category = "image"),
            DriveFileEntryDto(name = "b.jpg", path = "/show/b.jpg", category = "image")
        )
        assertNull(findTvPosterForVideo(video, ambiguous))
    }

    @Test
    fun `formats remaining watch duration cleanly`() {
        assertEquals("剩余 26 分钟", formatTvRemainingText(600.0, 2160.0))
        assertEquals("剩余 1 小时 12 分", formatTvRemainingText(0.0, 4320.0))
        assertEquals("剩余 2 小时", formatTvRemainingText(0.0, 7200.0))
        assertEquals("即将看完", formatTvRemainingText(580.0, 600.0))
        assertEquals("看到 02:05", formatTvRemainingText(125.0, 0.0))
    }

    @Test
    fun `reorders pins and sorts favorite folders`() {
        val favs = listOf(
            QuickAccessItemDto(driveId = "d2", driveName = "夸克", path = "/s10", name = "Show10", isDir = true),
            QuickAccessItemDto(driveId = "d1", driveName = "百度", path = "/a", name = "Anime", isDir = true),
            QuickAccessItemDto(driveId = "d2", driveName = "夸克", path = "/s2", name = "Show2", isDir = true)
        )
        assertEquals(listOf("Anime", "Show10", "Show2"), moveFavoriteFolder(favs, 1, 0).map { it.name })
        assertEquals(listOf("Show2", "Show10", "Anime"), pinFavoriteFolderToTop(favs, 2).map { it.name })
        assertEquals(listOf("Anime", "Show2", "Show10"), sortFavoriteFoldersByName(favs).map { it.name })
        assertEquals(listOf("Show2", "Show10", "Anime"), sortFavoriteFoldersByDrive(favs).map { it.name })
    }

    @Test
    fun `resolves auto resume target safely`() {
        val drives = listOf(
            DriveEntityDto(id = "d1", name = "百度", isTempShare = false, crypt = DriveCryptDto(enabled = false)),
            DriveEntityDto(id = "d2", name = "全盘加密", isTempShare = false, crypt = DriveCryptDto(enabled = true, scopePrefix = "/")),
            DriveEntityDto(id = "d3", name = "临时分享", isTempShare = true)
        )
        val okLoc = TvLastWatchedLocation(driveId = "d1", dirPath = "/movies", dirName = "movies", videoPath = "/movies/a.mp4")
        assertNotNull(resolveAutoResumeTarget(true, okLoc, drives))
        assertNull(resolveAutoResumeTarget(false, okLoc, drives))
        assertNull(resolveAutoResumeTarget(true, okLoc.copy(driveId = "d2"), drives))
        assertNull(resolveAutoResumeTarget(true, okLoc.copy(driveId = "d3"), drives))
        assertNull(resolveAutoResumeTarget(true, okLoc.copy(driveId = "missing"), drives))
        assertNull(resolveAutoResumeTarget(true, okLoc.copy(dirPath = "/../secret"), drives))
    }

    @Test
    fun `filters encrypted favorite folders and whole encrypted drives`() {
        val favs = listOf(
            QuickAccessItemDto(driveId = "d1", path = "/movies", name = "电影", isDir = true, inCryptScope = false),
            QuickAccessItemDto(driveId = "d1", path = "/vault", name = "私密", isDir = true, inCryptScope = true),
            QuickAccessItemDto(driveId = "d1", path = "/a.mp4", name = "单集", isDir = false, inCryptScope = false)
        )
        assertEquals(listOf("电影"), filterTvFavoriteFolders(favs).map { it.name })

        assertTrue(isWholeDriveEncrypted(true, ""))
        assertTrue(isWholeDriveEncrypted(true, "/"))
        assertFalse(isWholeDriveEncrypted(true, "/vault"))
        assertFalse(isWholeDriveEncrypted(false, "/"))
    }

    @Test
    fun `computes accelerating seek deltas and validates private lan ipv4`() {
        assertEquals(15_000L, tvSeekDeltaMs(true, 0))
        assertEquals(-15_000L, tvSeekDeltaMs(false, 2))
        assertEquals(30_000L, tvSeekDeltaMs(true, 5))
        assertEquals(-60_000L, tvSeekDeltaMs(false, 12))

        assertTrue(isValidPrivateLanIpv4("192.168.1.25"))
        assertTrue(isValidPrivateLanIpv4("10.0.0.8"))
        assertTrue(isValidPrivateLanIpv4("172.16.5.2"))
        assertFalse(isValidPrivateLanIpv4("127.0.0.1"))
        assertFalse(isValidPrivateLanIpv4("8.8.8.8"))
        assertFalse(isValidPrivateLanIpv4("172.32.0.1"))
    }

    @Test
    fun `handles subtitle style presets and timeline offset formatting`() {
        assertEquals(TvSubtitleSizePreset.LARGE, TvSubtitleSizePreset.MEDIUM.next())
        assertEquals(TvSubtitleSizePreset.SMALL, TvSubtitleSizePreset.fromKey("small"))
        assertEquals(TvSubtitleSizePreset.MEDIUM, TvSubtitleSizePreset.fromKey("unknown"))
        assertEquals(TvSubtitleEdgePreset.DROP_SHADOW, TvSubtitleEdgePreset.OUTLINE.next())
        assertEquals(TvSubtitleColorPreset.YELLOW, TvSubtitleColorPreset.WHITE.next())
        assertEquals(TvSubtitleBgPreset.SEMI, TvSubtitleBgPreset.TRANSPARENT.next())

        assertEquals("0.0s", formatSubtitleOffsetLabel(0))
        assertEquals("+0.5s", formatSubtitleOffsetLabel(500))
        assertEquals("-1.5s", formatSubtitleOffsetLabel(-1500))
        assertEquals(60_000, clampSubtitleOffsetMs(120_000))
        assertEquals(-60_000, clampSubtitleOffsetMs(-120_000))
    }

    @Test
    fun `manages search history deduplication and encoding`() {
        val h1 = recordTvSearchHistory(emptyList(), " Dune ")
        val h2 = recordTvSearchHistory(h1, "Avatar")
        val h3 = recordTvSearchHistory(h2, "dune")
        assertEquals(listOf("dune", "Avatar"), h3)

        val removed = removeTvSearchHistoryItem(h3, "AVATAR")
        assertEquals(listOf("dune"), removed)

        val encoded = encodeTvSearchHistory(h3)
        assertEquals(h3, decodeTvSearchHistory(encoded))
        assertTrue(decodeTvSearchHistory("not-json").isEmpty())
        assertEquals(12, (1..15).fold(emptyList<String>()) { acc, i -> recordTvSearchHistory(acc, "kw$i") }.size)
    }

    @Test
    fun `hashes and verifies pin securely without plaintext`() {
        assertTrue(isValidTvPinFormat("1234"))
        assertTrue(isValidTvPinFormat("123456"))
        assertFalse(isValidTvPinFormat("123"))
        assertFalse(isValidTvPinFormat("1234567"))
        assertFalse(isValidTvPinFormat("12ab"))

        val salt1 = generateTvPinSaltHex()
        val salt2 = generateTvPinSaltHex()
        val digest = hashTvPin("2580", salt1)
        assertEquals(64, digest.length)
        assertFalse(digest.contains("2580"))
        assertTrue(verifyTvPin("2580", salt1, digest))
        assertFalse(verifyTvPin("2581", salt1, digest))
        assertFalse(verifyTvPin("2580", salt2, digest))
        assertFalse(verifyTvPin("abc", salt1, digest))
    }

    @Test
    fun `selects abi matched tv apk and respects dismissed update version`() {
        val arm64 = selectTvApkDownloadChoice(
            supportedAbis = listOf("arm64-v8a", "armeabi-v7a"),
            arm64Url = "https://dl.example.com/arm64.apk",
            armeabiUrl = "https://dl.example.com/armeabi.apk",
            releaseUrl = "https://github.com/lcq3327/rockpan/releases/tag/v2.16.0"
        )
        assertTrue(arm64.isDirectApk)
        assertEquals("https://dl.example.com/arm64.apk", arm64.url)

        val arm32 = selectTvApkDownloadChoice(
            supportedAbis = listOf("armeabi-v7a"),
            arm64Url = "https://dl.example.com/arm64.apk",
            armeabiUrl = "https://dl.example.com/armeabi.apk",
            releaseUrl = "https://github.com/lcq3327/rockpan/releases/tag/v2.16.0"
        )
        assertEquals("https://dl.example.com/armeabi.apk", arm32.url)

        val fallback = selectTvApkDownloadChoice(
            supportedAbis = listOf("x86_64"),
            arm64Url = "",
            armeabiUrl = "",
            releaseUrl = "https://github.com/lcq3327/rockpan/releases/tag/v2.16.0"
        )
        assertFalse(fallback.isDirectApk)
        assertTrue(fallback.url.contains("releases/tag/v2.16.0"))

        assertTrue(shouldShowTvUpdateNotice(true, "v2.16.0", ""))
        assertFalse(shouldShowTvUpdateNotice(true, "v2.16.0", "v2.16.0"))
        assertFalse(shouldShowTvUpdateNotice(false, "v2.16.0", ""))
    }

    @Test
    fun `formats tv sync pin and countdown cleanly`() {
        assertEquals("482 917", formatTvSyncPin("482917"))
        assertEquals("1234", formatTvSyncPin("1234"))
        assertEquals("2:55", formatTvSyncCountdown(175L))
        assertEquals("0:00", formatTvSyncCountdown(-5L))
    }

    @Test
    fun `resolves series primary action and cross drive season queue`() {
        assertEquals("★ 8.6", formatTvRatingBadge(8.64))
        assertEquals("", formatTvRatingBadge(0.0))
        assertEquals("特别篇", buildTvSeasonLabel(0))
        assertEquals("第 2 季", buildTvSeasonLabel(2))
        assertEquals("刚刚扫描", formatTvLibraryScanTime(1000L, 1020L))
        assertEquals("尚未扫描", formatTvLibraryScanTime(0L, 1020L))

        val show = MediaLibraryItemDto(
            id = "ser-1",
            kind = "series",
            title = "庆余年",
            driveId = "d1",
            driveIds = listOf("d1", "d2"),
            posterPath = "/show/poster.jpg",
            posterDriveId = "d1",
            seasons = listOf(
                MediaLibrarySeasonDto(
                    season = 1,
                    label = "第 1 季",
                    posterPath = "/show/s1.jpg",
                    posterDriveId = "d1",
                    episodes = listOf(
                        MediaLibraryEpisodeDto(driveId = "d1", path = "/s1/e1.mkv", fileName = "e1.mkv", season = 1, episode = 1, completed = true, updatedAt = 100L),
                        MediaLibraryEpisodeDto(driveId = "d1", path = "/s1/e2.mkv", fileName = "e2.mkv", season = 1, episode = 2, completed = false, updatedAt = 0L)
                    )
                ),
                MediaLibrarySeasonDto(
                    season = 2,
                    label = "第 2 季",
                    posterPath = "/show/s1-on-d1.jpg",
                    posterDriveId = "d1",
                    episodes = listOf(
                        MediaLibraryEpisodeDto(driveId = "d2", path = "/s2/e1.mkv", fileName = "e1.mkv", season = 2, episode = 1, completed = false)
                    )
                )
            )
        )
        val act1 = resolveTvSeriesPrimaryAction(show)
        assertNotNull(act1)
        assertEquals("播放下一集 S01E02", act1?.label)
        assertEquals(0, act1?.seasonIndex)
        assertEquals(1, act1?.episodeIndex)

        val bundle = collectTvSeasonPlaybackPayload(show, 0, 1)
        assertNotNull(bundle)
        assertEquals("d1", bundle?.driveId)
        assertEquals(2, bundle?.videos?.size)
        assertEquals(1, bundle?.initialIndex)
        assertEquals("/show/s1.jpg", bundle?.posterByPath?.get("/s1/e2.mkv"))

        // 跨盘第 2 季（d2）不可误把 d1 的季/剧集海报塞进 d2 播放队列 posterByPath
        val bundleD2 = collectTvSeasonPlaybackPayload(show, 1, 0)
        assertNotNull(bundleD2)
        assertEquals("d2", bundleD2?.driveId)
        assertTrue(bundleD2?.posterByPath.orEmpty().isEmpty())
    }

    @Test
    fun `normalizes track language codes and Chinese labels`() {
        assertEquals("zh", normalizeTvTrackLang("chi"))
        assertEquals("zh", normalizeTvTrackLang("zh-Hans"))
        assertEquals("zh", normalizeTvTrackLang("und", "国语中字"))
        assertEquals("ja", normalizeTvTrackLang("jpn"))
        assertEquals("ja", normalizeTvTrackLang("", "日语原声"))
        assertEquals("en", normalizeTvTrackLang("eng"))
        assertEquals("ko", normalizeTvTrackLang("kor", "韩语"))
    }

    @Test
    fun `matches audio and subtitle tracks with dir memory priority`() {
        val audio = listOf(
            TvTrackCandidate(0, "eng", "English DTS"),
            TvTrackCandidate(1, "jpn", "日语 2.0"),
            TvTrackCandidate(2, "chi", "国语配音")
        )
        assertEquals(2, matchTvAudioTrackIndex(audio, null, "zh"))
        assertEquals(
            1,
            matchTvAudioTrackIndex(
                audio,
                TvTrackMemoryEntry(audioLang = "en", audioLabel = "日语 2.0"),
                "zh"
            )
        )
        assertEquals(
            0,
            matchTvAudioTrackIndex(
                audio,
                TvTrackMemoryEntry(audioLang = "en"),
                "zh"
            )
        )
        assertEquals(-1, matchTvAudioTrackIndex(audio, null, "auto"))

        val extSubs = listOf(
            DriveSubtitleTrackDto(name = "ep1.en.srt", path = "/ep1.en.srt", lang = "en", label = "英文"),
            DriveSubtitleTrackDto(name = "ep1.chs.srt", path = "/ep1.chs.srt", lang = "chi", label = "简中")
        )
        assertEquals("/ep1.chs.srt", matchTvExternalSubtitle(extSubs, null, "zh")?.path)
        assertNull(matchTvExternalSubtitle(extSubs, TvTrackMemoryEntry(subtitleMode = "off"), "zh"))
        assertNull(matchTvExternalSubtitle(extSubs, TvTrackMemoryEntry(subtitleMode = "embedded", subtitleLang = "zh"), "zh"))
        assertEquals(
            "/ep1.en.srt",
            matchTvExternalSubtitle(extSubs, TvTrackMemoryEntry(subtitleMode = "external", subtitleLabel = "英文"), "zh")?.path
        )

        val embSubs = listOf(
            TvTrackCandidate(0, "eng", "English"),
            TvTrackCandidate(1, "zho", "简体中文")
        )
        assertEquals(-2, matchTvEmbeddedSubtitleIndex(embSubs, null, "off"))
        assertEquals(-2, matchTvEmbeddedSubtitleIndex(embSubs, TvTrackMemoryEntry(subtitleMode = "off"), "zh"))
        assertEquals(1, matchTvEmbeddedSubtitleIndex(embSubs, null, "zh"))
        assertEquals(
            0,
            matchTvEmbeddedSubtitleIndex(embSubs, TvTrackMemoryEntry(subtitleMode = "embedded", subtitleLabel = "English"), "zh")
        )
    }

    @Test
    fun `persists track memory map with lru cap`() {
        var map = emptyMap<String, TvTrackMemoryEntry>()
        for (i in 1..66) {
            map = upsertTvTrackMemory(
                existing = map,
                key = "d1:/show$i",
                entry = TvTrackMemoryEntry(audioLang = "ja", subtitleOffsetMs = 120_000, updatedAt = i.toLong()),
                maxEntries = 64
            )
        }
        assertEquals(64, map.size)
        assertFalse(map.containsKey("d1:/show1"))
        assertFalse(map.containsKey("d1:/show2"))
        assertEquals(60_000, map["d1:/show66"]?.subtitleOffsetMs)

        val decoded = decodeTvTrackMemoryMap(encodeTvTrackMemoryMap(map))
        assertEquals(64, decoded.size)
        assertEquals("ja", decoded["d1:/show66"]?.audioLang)
    }

    @Test
    fun `classifies playback errors and reconnect backoff`() {
        val ioPlan = classifyTvPlaybackError(2004, "HTTP 403 Forbidden")
        assertEquals(TvPlaybackErrorKind.NETWORK_OR_LINK, ioPlan.kind)
        assertEquals(3, ioPlan.autoReconnectMax)
        assertFalse(ioPlan.preferExternalPlayer)

        val decPlan = classifyTvPlaybackError(4003, "MediaCodecVideoRenderer error")
        assertEquals(TvPlaybackErrorKind.DECODER, decPlan.kind)
        assertEquals(0, decPlan.autoReconnectMax)
        assertTrue(decPlan.preferExternalPlayer)

        val authPlan = classifyTvPlaybackError(2004, "401 need_relogin")
        assertEquals(TvPlaybackErrorKind.AUTH_EXPIRED, authPlan.kind)
        assertEquals(0, authPlan.autoReconnectMax)

        val genPlan = classifyTvPlaybackError(1000, "unexpected error")
        assertEquals(TvPlaybackErrorKind.GENERIC, genPlan.kind)
        assertEquals(2, genPlan.autoReconnectMax)

        assertEquals(1_500L, tvReconnectBackoffMs(1))
        assertEquals(3_000L, tvReconnectBackoffMs(2))
        assertEquals(5_000L, tvReconnectBackoffMs(3))
        assertTrue(tvReconnectStageLabel(1).contains("恢复"))
        assertTrue(tvReconnectStageLabel(2).contains("直链"))
        assertTrue(tvReconnectStageLabel(3).contains("重置"))
    }

    @Test
    fun `handles merged 4-tab navigation and library empty states`() {
        assertEquals(listOf("library", "drives", "search", "settings"), TV_TOP_NAV_KEYS)
        assertEquals(0, resolveTvNavTabIndex(0, -1))
        assertEquals(1, resolveTvNavTabIndex(0, 1))
        assertEquals(3, resolveTvNavTabIndex(2, 5))
        assertEquals(0, resolveTvNavTabIndex(1, -1))

        assertEquals(TvLibraryEmptyState.NO_DRIVES, resolveTvLibraryEmptyState(0, 0, 0))
        assertEquals(TvLibraryEmptyState.NO_DRIVES, resolveTvLibraryEmptyState(0, 2, 10))
        assertEquals(TvLibraryEmptyState.NO_SOURCES, resolveTvLibraryEmptyState(2, 0, 0))
        assertEquals(TvLibraryEmptyState.READY, resolveTvLibraryEmptyState(2, 1, 0))
        assertEquals(TvLibraryEmptyState.READY, resolveTvLibraryEmptyState(1, 0, 3))
    }

    @Test
    fun `formats hero metadata and merges continue watching deduplicated`() {
        val movie = MediaLibraryItemDto(
            id = "m-1",
            kind = "movie",
            title = "沙丘2",
            year = 2024,
            rating = 8.46,
            plot = "保罗·厄崔迪与弗雷曼人同行。",
            genres = listOf("科幻", "冒险", "剧情"),
            qualityTags = listOf("4K", "DV", "HDR"),
            audioTags = listOf("Atmos"),
            posterPath = "/movies/dune/poster.jpg",
            backdropPath = "/movies/dune/backdrop.jpg",
            driveId = "d1",
            driveLabel = "夸克网盘",
            positionSec = 600.0,
            durationSec = 3600.0
        )
        val heroMovie = buildTvHeroShowcaseFromLibraryItem(movie)
        assertEquals("沙丘2", heroMovie.title)
        assertEquals("/movies/dune/backdrop.jpg", heroMovie.backdropPath)
        assertEquals("★ 8.5", heroMovie.ratingBadge)
        assertTrue(heroMovie.metaLineItems.contains("2024"))
        assertTrue(heroMovie.metaLineItems.contains("剩余 50 分钟"))
        assertTrue(heroMovie.techTags.contains("4K"))
        assertTrue(heroMovie.techTags.contains("Atmos"))
        assertTrue(heroMovie.synopsis.contains("弗雷曼人"))

        val cwLib = MediaContinueWatchingDto(
            key = "cw-1",
            kind = "series",
            isUpNext = true,
            title = "庆余年",
            episodeBadge = "S01E05",
            driveId = "d1",
            driveLabel = "百度网盘",
            path = "/show/s1/e5.mkv",
            fileName = "庆余年.S01E05.2160p.HDR10.mkv",
            posterPath = "/show/poster.jpg"
        )
        val heroCw = buildTvHeroShowcaseFromContinueWatching(cwLib)
        assertEquals("庆余年", heroCw.title)
        assertTrue(heroCw.metaLineItems.contains("下一集待看"))
        assertTrue(heroCw.metaLineItems.contains("S01E05"))
        assertTrue(heroCw.techTags.contains("4K"))

        val recents = listOf(
            // 重复条目应被去重
            RecentMediaProgressItemDto(
                driveId = "d1",
                driveLabel = "百度网盘",
                path = "/show/s1/e5.mkv",
                fileName = "庆余年.S01E05.2160p.HDR10.mkv",
                positionSec = 100.0,
                durationSec = 2400.0
            ),
            // 非库内直播条目应并入并清洗片名
            RecentMediaProgressItemDto(
                driveId = "d2",
                driveLabel = "天翼云盘",
                path = "/raw/Interstellar.2014.2160p.BluRay.HDR10.HEVC.mkv",
                fileName = "Interstellar.2014.2160p.BluRay.HDR10.HEVC.mkv",
                positionSec = 900.0,
                durationSec = 6000.0
            )
        )
        val merged = mergeTvContinueWatching(listOf(cwLib), recents, maxItems = 10)
        assertEquals(2, merged.size)
        assertEquals("庆余年", merged[0].title)
        assertTrue(merged[1].title.contains("Interstellar"))
        assertFalse(merged[1].title.contains("2160p"))
        assertFalse(merged[1].title.contains("BluRay"))
    }

    @Test
    fun `resolves cross-drive episode still source with safe driveId binding`() {
        val crossDriveShow = MediaLibraryItemDto(
            id = "s-1",
            kind = "series",
            title = "三体",
            driveId = "d1",
            driveIds = listOf("d1", "d2"),
            posterPath = "/s/poster-a.jpg",
            posterDriveId = "d1",
            backdropPath = "/s/fanart-b.jpg",
            backdropDriveId = "d2"
        )
        val s2OnD2 = MediaLibrarySeasonDto(
            season = 2,
            label = "第 2 季",
            posterPath = "/s2/season2-b.jpg",
            posterDriveId = "d2"
        )
        val epWithBackdrop = MediaLibraryEpisodeDto(
            driveId = "d2",
            path = "/s2/e1.mkv",
            backdropPath = "/s2/e1-thumb.jpg",
            backdropDriveId = "d2"
        )
        val r1 = resolveTvEpisodeStillSource(crossDriveShow, s2OnD2, epWithBackdrop)
        assertEquals(TvImageSourceRef("d2", "/s2/e1-thumb.jpg"), r1)

        // 单集无独立剧照 -> 回退季封面（使用 season.posterDriveId = d2，绝不用 item.driveId = d1）
        val epFallbackSeason = MediaLibraryEpisodeDto(driveId = "d2", path = "/s2/e2.mkv")
        val r2 = resolveTvEpisodeStillSource(crossDriveShow, s2OnD2, epFallbackSeason)
        assertEquals(TvImageSourceRef("d2", "/s2/season2-b.jpg"), r2)

        // 季无封面 -> 回退剧集背景图（使用 item.backdropDriveId = d2）
        val r3 = resolveTvEpisodeStillSource(crossDriveShow, s2OnD2.copy(posterPath = "", posterDriveId = ""), epFallbackSeason)
        assertEquals(TvImageSourceRef("d2", "/s/fanart-b.jpg"), r3)

        // 跨盘剧集若来源 driveId 缺失且无法确认同盘 -> 严禁猜盘，返回 null 回退本地渐变占位
        val legacyCrossDriveShow = MediaLibraryItemDto(
            id = "s-legacy",
            kind = "series",
            title = "跨盘旧索引",
            driveId = "d1",
            driveIds = listOf("d1", "d2"),
            posterPath = "/a/poster.jpg",
            backdropPath = "/b/fanart.jpg"
        )
        val legacySeason = MediaLibrarySeasonDto(season = 2, posterPath = "/b/s2.jpg")
        val legacyEp = MediaLibraryEpisodeDto(driveId = "d2", path = "/b/e1.mkv", backdropPath = "/a/fanart.jpg")
        assertNull(resolveTvLibraryPosterSource(legacyCrossDriveShow))
        assertNull(resolveTvLibraryBackdropSource(legacyCrossDriveShow))
        assertNull(resolveTvSeasonPosterSource(legacyCrossDriveShow, legacySeason))
        assertNull(resolveTvEpisodeStillSource(legacyCrossDriveShow, legacySeason, legacyEp))

        // 跨盘继续观看卡片：有来源盘 ID 时精准绑定，缺失来源盘 ID 时不拿 B 盘猜 A 盘
        val cwValid = MediaContinueWatchingDto(
            key = "upnext|s-1",
            kind = "series",
            isUpNext = true,
            libraryItemId = "s-1",
            driveId = "d2",
            path = "/s2/e1.mkv",
            posterPath = "/s/poster-a.jpg",
            posterDriveId = "d1",
            backdropPath = "/s/fanart-b.jpg",
            backdropDriveId = "d2"
        )
        assertEquals(TvImageSourceRef("d2", "/s/fanart-b.jpg"), resolveTvContinueWatchingArtworkSource(cwValid))
        val cwMissingSource = cwValid.copy(posterDriveId = "", backdropDriveId = "")
        assertNull(resolveTvContinueWatchingArtworkSource(cwMissingSource))

        // 单盘旧索引可安全确认同盘并回退 item.driveId
        val singleDriveShow = MediaLibraryItemDto(
            id = "s-single",
            kind = "series",
            title = "单盘剧",
            driveId = "d1",
            driveIds = listOf("d1"),
            posterPath = "/d1/poster.jpg",
            backdropPath = "/d1/fanart.jpg"
        )
        assertEquals(TvImageSourceRef("d1", "/d1/poster.jpg"), resolveTvLibraryPosterSource(singleDriveShow))
        assertEquals(TvImageSourceRef("d1", "/d1/fanart.jpg"), resolveTvLibraryBackdropSource(singleDriveShow))
        assertEquals(
            TvImageSourceRef("d1", "/d1/s1.jpg"),
            resolveTvEpisodeStillSource(singleDriveShow, MediaLibrarySeasonDto(1, posterPath = "/d1/s1.jpg"), MediaLibraryEpisodeDto(driveId = "d1", path = "/d1/e1.mkv"))
        )
    }

    @Test
    fun `passes through player keys for heavy osd error reconnect and countdown overlays`() {
        // 正常播放（隐藏/轻态 OSD 且无浮层）由底层播放器处理快进/暂停
        assertFalse(
            shouldPassThroughTvPlayerKeys(
                osdLayer = TvPlayerOsdLayer.HIDDEN,
                hasErrorOverlay = false,
                hasReconnectOverlay = false,
                nextCountdownSec = 0
            )
        )
        assertFalse(
            shouldPassThroughTvPlayerKeys(
                osdLayer = TvPlayerOsdLayer.LIGHT,
                hasErrorOverlay = false,
                hasReconnectOverlay = false,
                nextCountdownSec = 0
            )
        )

        // 重态面板 / 错误浮层 / 重连浮层 / 片尾倒计时浮层 必须放行按键给上层按钮
        assertTrue(
            shouldPassThroughTvPlayerKeys(
                osdLayer = TvPlayerOsdLayer.HEAVY,
                hasErrorOverlay = false,
                hasReconnectOverlay = false,
                nextCountdownSec = 0
            )
        )
        assertTrue(
            shouldPassThroughTvPlayerKeys(
                osdLayer = TvPlayerOsdLayer.HIDDEN,
                hasErrorOverlay = true,
                hasReconnectOverlay = false,
                nextCountdownSec = 0
            )
        )
        assertTrue(
            shouldPassThroughTvPlayerKeys(
                osdLayer = TvPlayerOsdLayer.LIGHT,
                hasErrorOverlay = false,
                hasReconnectOverlay = true,
                nextCountdownSec = 0
            )
        )
        assertTrue(
            shouldPassThroughTvPlayerKeys(
                osdLayer = TvPlayerOsdLayer.HIDDEN,
                hasErrorOverlay = false,
                hasReconnectOverlay = false,
                nextCountdownSec = 5
            )
        )
    }

    @Test
    fun `cleans player osd title and builds tech badges cleanly`() {
        val t1 = formatTvPlayerOsdTitle("Dune.Part.Two.2024.2160p.BluRay.REMUX.DV.HDR10.Atmos.HEVC.mkv")
        assertTrue(t1.contains("Dune Part Two"))
        assertFalse(t1.contains(".mkv"))
        assertFalse(t1.contains("2160p"))
        assertFalse(t1.contains("BluRay"))
        assertFalse(t1.contains("REMUX"))

        val t2 = formatTvPlayerOsdTitle("庆余年.S01E08.1080p.WEB-DL.H265.mp4")
        assertTrue(t2.contains("庆余年"))
        assertTrue(t2.contains("S01E08"))
        assertFalse(t2.contains("WEB-DL"))
        assertFalse(t2.contains(".mp4"))

        val badges = buildTvPlayerTechBadges(
            qualityLabel = "原画",
            audioLabel = "国语 TrueHD",
            subtitleLabel = "简中特效",
            qualityTags = listOf("4K", "DV", "Atmos"),
            playbackSpeed = 1.25f
        )
        assertEquals(listOf("原画", "4K", "DV", "Atmos", "国语 TrueHD", "字幕: 简中特效", "1.25x"), badges)

        val defaultBadges = buildTvPlayerTechBadges(
            qualityLabel = "1080p",
            audioLabel = "默认音轨",
            subtitleLabel = "无字幕",
            qualityTags = emptyList(),
            playbackSpeed = 1.0f
        )
        assertEquals(listOf("1080p"), defaultBadges)
    }

    @Test
    fun `transitions two-layer player osd state deterministically`() {
        // 播放中按暂停 -> 轻态 OSD；暂停态超时不自动隐藏
        val pausedLight = reduceTvPlayerOsdLayer(TvPlayerOsdLayer.HIDDEN, TvPlayerOsdAction.PLAY_PAUSE_TOGGLE, isPlayingAfter = false)
        assertEquals(TvPlayerOsdLayer.LIGHT, pausedLight)
        assertEquals(
            TvPlayerOsdLayer.LIGHT,
            reduceTvPlayerOsdLayer(pausedLight, TvPlayerOsdAction.AUTO_HIDE_TIMEOUT, isPlayingAfter = false)
        )

        // 恢复播放 -> 轻态 OSD，3 秒超时后隐藏
        val resumedLight = reduceTvPlayerOsdLayer(pausedLight, TvPlayerOsdAction.PLAY_PAUSE_TOGGLE, isPlayingAfter = true)
        assertEquals(TvPlayerOsdLayer.LIGHT, resumedLight)
        assertEquals(
            TvPlayerOsdLayer.HIDDEN,
            reduceTvPlayerOsdLayer(resumedLight, TvPlayerOsdAction.AUTO_HIDE_TIMEOUT, isPlayingAfter = true)
        )

        // 快进快退呼出轻态 OSD；下键打开重态面板；返回键优先关闭重态面板
        val seekLight = reduceTvPlayerOsdLayer(TvPlayerOsdLayer.HIDDEN, TvPlayerOsdAction.SEEK, isPlayingAfter = true)
        assertEquals(TvPlayerOsdLayer.LIGHT, seekLight)
        val heavy = reduceTvPlayerOsdLayer(seekLight, TvPlayerOsdAction.OPEN_PANEL, isPlayingAfter = true)
        assertEquals(TvPlayerOsdLayer.HEAVY, heavy)
        // 重态面板不因自动超时隐藏
        assertEquals(TvPlayerOsdLayer.HEAVY, reduceTvPlayerOsdLayer(heavy, TvPlayerOsdAction.AUTO_HIDE_TIMEOUT, isPlayingAfter = true))
        // 重态按返回 -> 收起回 HIDDEN
        assertEquals(TvPlayerOsdLayer.HIDDEN, reduceTvPlayerOsdLayer(heavy, TvPlayerOsdAction.BACK_PRESS, isPlayingAfter = true))
        // 轻态按返回保持轻态（由双击返回退出逻辑处理）
        assertEquals(TvPlayerOsdLayer.LIGHT, reduceTvPlayerOsdLayer(seekLight, TvPlayerOsdAction.BACK_PRESS, isPlayingAfter = true))
    }
}
