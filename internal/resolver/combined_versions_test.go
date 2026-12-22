package resolver

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/braedonsaunders/ether/internal/config"
	"github.com/braedonsaunders/ether/internal/core"
	"github.com/braedonsaunders/ether/internal/releaseparse"
)

func combinedReleases() []core.Release {
	return []core.Release{
		rel("uhd", "The.Signal.1999.2160p.UHD.BluRay.REMUX.HEVC.TrueHD.7.1-TOP", 60000),
		rel("hdbest", "The.Signal.1999.1080p.BluRay.x265.DTS-HD.MA.5.1-ONE", 16000),
		rel("hdboth", "The.Signal.1999.1080p.HDTV.x264.ITA.ENG-TWO", 4000),
		rel("hdita", "The.Signal.1999.1080p.HDTV.x264.ITA-THREE", 3000),
	}
}

func combinedTitle() *core.Title {
	title := matrixTitle()
	title.Language = "en"
	return title
}

func combinedService(t *testing.T, cfg config.Config, releases []core.Release) *Service {
	t.Helper()
	svc := New(&fakeIndexer{releases: releases}, fakeHealth{}, nil, cfg, Options{})
	t.Cleanup(func() { svc.Close() })
	return svc
}

func combinedRequest(langs ...string) core.ResolveRequest {
	return core.ResolveRequest{Title: combinedTitle(), Client: appleTVCaps(), User: &core.User{ID: 7, AudioLanguages: langs}}
}

func menuByLabel(t *testing.T, svc *Service, req core.ResolveRequest) ([]string, map[string]core.ReleaseVariant) {
	t.Helper()
	vs, err := svc.Variants(context.Background(), req, core.MaxVariants)
	if err != nil {
		t.Fatal(err)
	}
	labels := make([]string, 0, len(vs))
	if len(vs) == 0 || !vs[0].Auto {
		t.Fatalf("menu has no Auto: %+v", vs)
	}
	byLabel := map[string]core.ReleaseVariant{}
	for _, v := range vs {
		labels = append(labels, v.Label)
		byLabel[v.Label] = v
	}
	// Outside the resolution menu Auto's label also names its release.
	byLabel["Auto"] = vs[0]
	return labels, byLabel
}

func resolveID(t *testing.T, svc *Service, req core.ResolveRequest) string {
	t.Helper()
	res, err := svc.Resolve(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return res.Release.ID
}

// A release that only says DUAL may carry the viewer's first language, so it
// beats a better encode known to lack it, but not a copy that names it.
func TestCombinedVersionsBareDualMenuAndPlay(t *testing.T) {
	cfg := testCfg()
	cfg.Resolver.CombinedVersions = true
	english := combinedReleases()[1]
	dual := rel("hddual", "The.Signal.1999.1080p.HDTV.x264.DUAL-TWO", 4000)
	spanish := rel("hdspa", "The.Signal.1999.1080p.HDTV.x264.SPANISH-THREE", 3000)
	if got := releaseparse.Parse(dual.Name).Languages; !slices.Equal(got, []string{releaseparse.LanguageDual}) {
		t.Fatalf("fixture languages = %v, want only dual", got)
	}
	for _, tc := range []struct {
		langs    []string
		releases []core.Release
		want     string
	}{
		{langs: []string{"es", "en"}, releases: []core.Release{english, dual}, want: dual.ID},
		{langs: []string{"es"}, releases: []core.Release{english, dual}, want: dual.ID},
		{langs: []string{"es", "en"}, releases: []core.Release{english, dual, spanish}, want: spanish.ID},
	} {
		svc := combinedService(t, cfg, tc.releases)
		req := combinedRequest(tc.langs...)
		primeSearchCache(t, svc, appleTVCaps())
		_, menu := menuByLabel(t, svc, req)
		if got, auto := menu["1080p"].Release.ID, menu["Auto"].Release.ID; got != tc.want || auto != tc.want {
			t.Fatalf("1080p %q auto %q, want %s", got, auto, tc.want)
		}
		if got := resolveID(t, svc, req); got != tc.want {
			t.Fatalf("Play = %q, want %s", got, tc.want)
		}
		picked := req
		picked.Prefer = menu["1080p"].ID
		if got := resolveID(t, svc, picked); got != tc.want {
			t.Fatalf("picked 1080p played %q, want %s", got, tc.want)
		}
	}
}

// The menu pick and the played release agree, for the 1080p slot and Auto.
func TestCombinedVersionsMenuAndPlay(t *testing.T) {
	releases := []core.Release{combinedReleases()[1], combinedReleases()[2], combinedReleases()[3]}
	for _, protocol := range []core.Protocol{"vela", "plex", "jellyfin"} {
		cfg := testCfg()
		cfg.Resolver.CombinedVersions = true
		svc := combinedService(t, cfg, releases)
		req := combinedRequest("en", "it")
		req.Client.Protocol = protocol
		if _, err := svc.Resolve(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		_, menu := menuByLabel(t, svc, req)
		if got := menu["1080p"].Release.ID; got != "hdboth" {
			t.Fatalf("%s: 1080p slot = %q, want hdboth", protocol, got)
		}
		auto := menu["Auto"].Release.ID
		if auto != "hdboth" {
			t.Fatalf("%s: menu Auto = %q, want hdboth", protocol, auto)
		}
		if got := resolveID(t, svc, req); got != auto {
			t.Fatalf("%s: Play = %q, menu Auto = %q", protocol, got, auto)
		}
		picked := req
		picked.Prefer = menu["1080p"].ID
		if got := resolveID(t, svc, picked); got != "hdboth" {
			t.Fatalf("%s: picked 1080p played %q", protocol, got)
		}
	}
}

func TestCombinedVersionsMenuLabelsAndTiers(t *testing.T) {
	cfg := testCfg()
	cfg.Resolver.CombinedVersions = true
	cfg.Resolver.LanguageVersions = true
	cfg.Resolver.SameQualityAlternatives = 3
	svc := combinedService(t, cfg, combinedReleases())
	req := combinedRequest("en", "it")
	primeSearchCache(t, svc, appleTVCaps())
	labels, menu := menuByLabel(t, svc, req)
	if want := []string{"Auto", "4K UHD", "1080p"}; !slices.Equal(labels, want) {
		t.Fatalf("labels = %v, want %v", labels, want)
	}
	for _, v := range menu {
		if core.VersionSlotLanguage(v.ID) != "" {
			t.Fatalf("language entry in combined mode: %+v", v)
		}
	}
	if menu["Auto"].Release.ID != "uhd" || menu["1080p"].Release.ID != "hdboth" {
		t.Fatalf("auto %q 1080p %q", menu["Auto"].Release.ID, menu["1080p"].Release.ID)
	}
	if got := resolveID(t, svc, req); got != "uhd" {
		t.Fatalf("Play = %q, want uhd: more languages must not displace 4K", got)
	}
	picked := req
	picked.Prefer = menu["1080p"].ID
	if got := resolveID(t, svc, picked); got != "hdboth" {
		t.Fatalf("picked 1080p played %q, want hdboth", got)
	}
}

func TestCombinedVersionsOwnerPinWins(t *testing.T) {
	cfg := testCfg()
	cfg.Resolver.CombinedVersions = true
	releases := combinedReleases()[1:]
	svc := combinedService(t, cfg, releases)
	req := combinedRequest("en", "it")
	primeSearchCache(t, svc, appleTVCaps())
	ranked, _, err := svc.rankCandidatesLocal(t.Context(), req, svc.cachedSearchRequest(req.Title),
		SelectProfile(cfg.Quality, req.Client, req.User), releases, nil, "hdbest", false)
	if err != nil || len(ranked) == 0 || ranked[0].rel.ID != "hdbest" {
		t.Fatalf("pinned release moved: %+v, %v", candidateIDs(ranked), err)
	}
}

// Changing the setting or the viewer's languages never serves an order
// cached for another one.
func TestCombinedVersionsNotServedFromCache(t *testing.T) {
	cfg := testCfg()
	svc := combinedService(t, cfg, combinedReleases()[1:])
	req := combinedRequest("en", "it")
	req.Client.Protocol = "vela"
	// A Play hands its ranking to the menu only from a playback search.
	ctx := core.WithIndexerPurpose(t.Context(), core.IndexerPurposePlayback)
	play := func() (string, string) {
		res, err := svc.Resolve(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		id := res.Release.ID
		if len(svc.versionRankings) == 0 {
			t.Fatal("Play cached no ranking, so this test misses the cached path")
		}
		_, menu := menuByLabel(t, svc, req)
		return id, menu["Auto"].Release.ID
	}
	offPlay, offAuto := play()
	if offPlay != "hdbest" || offAuto != "hdbest" {
		t.Fatalf("off: play %q auto %q, want hdbest", offPlay, offAuto)
	}
	cfg.Resolver.CombinedVersions = true
	svc.UpdateConfig(cfg)
	if p, a := play(); p != "hdboth" || a != "hdboth" {
		t.Fatalf("on: play %q auto %q, want hdboth", p, a)
	}
	// The second read is served by the cached ranking.
	if p, a := play(); p != "hdboth" || a != "hdboth" {
		t.Fatalf("on, cached: play %q auto %q, want hdboth", p, a)
	}
	req.User = &core.User{ID: 8, AudioLanguages: []string{"it"}}
	if p, a := play(); p == "hdbest" || a != p {
		t.Fatalf("italian viewer: play %q auto %q", p, a)
	}
}

func TestPreferLanguageCoverage(t *testing.T) {
	cfg := testCfg()
	cfg.Resolver.CombinedVersions = true
	svc := combinedService(t, cfg, nil)
	cand := func(id string, height int, langs ...string) candidate {
		r := langRel(id, langs...)
		r.Info.Height = height
		return candidate{rel: r, langOK: true}
	}
	uhd := cand("uhd", 2160, "english")
	one := cand("one", 1080, "english")
	both := cand("both", 1080, "english", "italian")
	multi := cand("multi", 1080, "multi")
	dual := cand("dual", 1080, "dual")
	es := cand("es", 1080, "spanish")
	de := cand("de", 1080, "german")
	dualItalian := cand("dualit", 1080, "dual")
	dualItalian.rel.SourceLanguage = "it"
	spanishFirst := []string{"spanish", "english"}
	for _, tc := range []struct {
		name     string
		in       []candidate
		langs    []string
		original string
		pin      string
		opts     coverageOptions
		want     []string
	}{
		{name: "more languages wins", in: []candidate{one, both}, want: []string{"both", "one"}},
		{name: "tie keeps rank", in: []candidate{both, cand("both2", 1080, "italian", "english")}, want: []string{"both", "both2"}},
		{name: "bare multi beats lacking the first language", in: []candidate{one, multi}, langs: spanishFirst, want: []string{"multi", "one"}},
		{name: "bare dual beats lacking the first language", in: []candidate{one, dual}, langs: spanishFirst, want: []string{"dual", "one"}},
		{name: "known first language beats bare multi", in: []candidate{multi, es}, langs: spanishFirst, want: []string{"es", "multi"}},
		{name: "known first language beats bare dual", in: []candidate{dual, es}, langs: spanishFirst, want: []string{"es", "dual"}},
		{name: "bare dual is unknown even for the original language", in: []candidate{dual, one}, want: []string{"one", "dual"}},
		{name: "bare releases tie", in: []candidate{multi, dual}, want: []string{"multi", "dual"}},
		{name: "bare releases tie, reversed", in: []candidate{dual, multi}, want: []string{"dual", "multi"}},
		{
			name: "bare beats lacking ranking's first language",
			in:   []candidate{both, dual},
			opts: coverageOptions{first: "german"}, want: []string{"dual", "both"},
		},
		{
			name: "ranking's first language beats bare",
			in:   []candidate{dual, de},
			opts: coverageOptions{first: "german"}, want: []string{"de", "dual"},
		},
		{
			name:  "source language names a bare dual",
			in:    []candidate{dual, dualItalian},
			langs: []string{"italian", "english"}, want: []string{"dualit", "dual"},
		},
		{name: "resolutions never swap", in: []candidate{uhd, one, both}, want: []string{"uhd", "both", "one"}},
		{name: "slots of other tiers stay", in: []candidate{one, uhd, both}, want: []string{"both", "uhd", "one"}},
		{name: "pin stays", in: []candidate{one, both}, pin: "one", want: []string{"one", "both"}},
		{
			name:  "first language beats count",
			in:    []candidate{one, cand("others", 1080, "spanish", "french")},
			langs: []string{"english", "spanish", "french"}, want: []string{"one", "others"},
		},
		{
			name:  "no first language reorders by count",
			in:    []candidate{cand("es", 1080, "spanish"), cand("esfr", 1080, "spanish", "french")},
			langs: []string{"english", "spanish", "french"}, want: []string{"esfr", "es"},
		},
		{
			name: "ranking's first language is kept",
			in:   []candidate{cand("de", 1080, "german"), both},
			opts: coverageOptions{first: "german"}, want: []string{"de", "both"},
		},
		{
			name: "preferred language tier does not block dual audio",
			in: func() []candidate {
				a := one
				a.trackPreference = 1
				return []candidate{a, both}
			}(),
			want: []string{"both", "one"},
		},
		{
			name: "original audio preference is kept",
			in: func() []candidate {
				ja := cand("ja", 1080, "japanese")
				ja.trackPreference = confirmedOriginalPreference
				return []candidate{ja, both}
			}(),
			original: "ja", opts: coverageOptions{preferOriginal: true}, want: []string{"ja", "both"},
		},
		{
			name: "unaccepted audio does not trade",
			in: func() []candidate {
				b := both
				b.langOK = false
				return []candidate{one, b}
			}(),
			want: []string{"one", "both"},
		},
		{
			name: "video encode does not beat a copy",
			in: func() []candidate {
				b := both
				b.videoPenalty = 1
				return []candidate{one, b}
			}(),
			want: []string{"one", "both"},
		},
		{
			name: "another cut does not trade",
			in: func() []candidate {
				b := both
				b.rel.Info.Edition = "Director's Cut"
				return []candidate{one, b}
			}(),
			want: []string{"one", "both"},
		},
	} {
		langs := tc.langs
		if langs == nil {
			langs = []string{"english", "italian"}
		}
		original := tc.original
		if original == "" {
			original = "en"
		}
		before := candidateIDs(tc.in)
		got := svc.preferLanguageCoverage(tc.in, langs, original, tc.pin, tc.opts)
		if ids := candidateIDs(got); !slices.Equal(ids, tc.want) {
			t.Errorf("%s: order = %v, want %v", tc.name, ids, tc.want)
		}
		if after := candidateIDs(tc.in); !slices.Equal(before, after) {
			t.Errorf("%s: input mutated: %v", tc.name, after)
		}
	}
}

func TestCombinedVersionsOffKeepsOrder(t *testing.T) {
	svc := combinedService(t, testCfg(), nil)
	in := []candidate{{rel: langRel("one", "english")}, {rel: langRel("both", "english", "italian")}}
	got := svc.applyLanguageCoverage(combinedRequest("en", "it"), core.QualityProfile{}, in, "")
	if ids := candidateIDs(got); !slices.Equal(ids, []string{"one", "both"}) {
		t.Fatalf("off changed the order: %v", ids)
	}
}

func TestCombinedLanguages(t *testing.T) {
	user := &core.User{AudioLanguages: []string{"en", "it", "fr", "de"}}
	cfg := testCfg()
	cfg.Resolver.LanguageVersions = true
	if got := combinedService(t, cfg, nil).combinedLanguages(core.QualityProfile{}, user); got != nil {
		t.Fatalf("off by default, got %v", got)
	}
	cfg.Resolver.CombinedVersions = true
	svc := combinedService(t, cfg, nil)
	if got, want := svc.combinedLanguages(core.QualityProfile{}, user), []string{"english", "italian", "french", "german"}; !slices.Equal(got, want) {
		t.Fatalf("languages = %v, want uncapped %v", got, want)
	}
	if got := svc.languageVersionLanguages(core.QualityProfile{}, user); got != nil {
		t.Fatalf("combined mode offers no language versions, got %v", got)
	}
}

func candidateIDs(cands []candidate) []string {
	ids := make([]string, 0, len(cands))
	for _, c := range cands {
		ids = append(ids, c.rel.ID)
	}
	return ids
}

// The control for the tests above: without the setting the dual-language
// copy does not rank first, so only coverage can explain the other picks.
func TestCombinedVersionsOffRanksSingleLanguageFirst(t *testing.T) {
	cfg := testCfg()
	cfg.Resolver.OneVersionPerResolution = true
	svc := combinedService(t, cfg, combinedReleases()[1:])
	req := combinedRequest("en", "it")
	primeSearchCache(t, svc, appleTVCaps())
	_, menu := menuByLabel(t, svc, req)
	if menu["1080p"].Release.ID != "hdbest" || resolveID(t, svc, req) != "hdbest" {
		t.Fatalf("off: 1080p %q, want hdbest", menu["1080p"].Release.ID)
	}
}

// A torrent just found uncached stays behind, whatever its languages.
func TestCombinedVersionsDoesNotPromoteUncached(t *testing.T) {
	cfg := testCfg()
	cfg.Resolver.CombinedVersions = true
	svc := combinedService(t, cfg, nil)
	torrent := func(id string, langs ...string) candidate {
		r := langRel(id, langs...)
		r.Protocol, r.InfoHash = core.ProtocolTorrent, id
		return candidate{rel: r, langOK: true}
	}
	ready, gone := torrent("ready", "english"), torrent("gone", "english", "italian")
	svc.noteUncachedTorrent(gone.rel)
	got := svc.preferLanguageCoverage([]candidate{ready, gone}, []string{"english", "italian"}, "en", "", coverageOptions{})
	if ids := candidateIDs(got); !slices.Equal(ids, []string{"ready", "gone"}) {
		t.Fatalf("order = %v, want the ready copy first", ids)
	}
}

// uncachedIndexer reports the listed releases as not cached on the debrid
// service.
type uncachedIndexer struct {
	*fakeIndexer
	gone map[string]bool
}

func (f uncachedIndexer) FetchNZB(ctx context.Context, r core.Release) ([]byte, error) {
	if f.gone[r.ID] {
		return nil, core.ErrNotCached
	}
	return f.fakeIndexer.FetchNZB(ctx, r)
}

// uncachedPair is two 1080p torrents with the same audio; best ranks first.
func uncachedPair() (best, other core.Release) {
	mk := func(id, name string, mb int64) core.Release {
		r := rel(id, name, mb)
		r.Protocol, r.InfoHash = core.ProtocolTorrent, id
		return r
	}
	return mk("aaaa", "The.Signal.1999.1080p.BluRay.x265.DTS-HD.MA.5.1.ITA.ENG-ONE", 12000),
		mk("bbbb", "The.Signal.1999.1080p.WEB-DL.x264.ITA.ENG-TWO", 8000)
}

// uncachedService serves uncachedPair with a primed search and a clock the
// returned function moves forward.
func uncachedService(t *testing.T, combined bool, gone ...string) (*Service, core.ResolveRequest, func(time.Duration)) {
	t.Helper()
	cfg := testCfg()
	cfg.Resolver.CombinedVersions = combined
	cfg.Resolver.OneVersionPerResolution = !combined
	best, other := uncachedPair()
	idx := uncachedIndexer{fakeIndexer: &fakeIndexer{releases: []core.Release{best, other}}, gone: map[string]bool{}}
	for _, id := range gone {
		idx.gone[id] = true
	}
	svc := New(idx, fakeHealth{}, nil, cfg, Options{})
	t.Cleanup(func() { svc.Close() })
	start := time.Now()
	var offset atomic.Int64
	svc.now = func() time.Time { return start.Add(time.Duration(offset.Load())) }
	req := combinedRequest("en", "it")
	req.Client.Protocol = "vela"
	primeSearchCache(t, svc, appleTVCaps())
	return svc, req, func(d time.Duration) { offset.Store(int64(d)) }
}

// noteMiss records what a failed pick of rel leaves behind.
func noteMiss(svc *Service, req core.ResolveRequest, rel core.Release) {
	svc.noteUncachedTorrent(rel)
	svc.noteFailedHealth(versionSourceKey(req.Title.Key, rel.ID))
}

// The slot offers a ready copy for as long as the miss is remembered, not only
// while the shorter title-scoped failure lasts.
func TestCombinedVersionsReplacesUncachedSlot(t *testing.T) {
	best, other := uncachedPair()
	svc, req, at := uncachedService(t, true)
	slot := func(want string) core.ReleaseVariant {
		t.Helper()
		_, menu := menuByLabel(t, svc, req)
		if got := menu["1080p"].Release.ID; got != want {
			t.Errorf("at %v: 1080p = %q, want %s", svc.now().Format(time.TimeOnly), got, want)
		}
		return menu["1080p"]
	}
	slot(best.ID)
	noteMiss(svc, req, best)
	for _, d := range []time.Duration{3 * time.Minute, 6 * time.Minute} {
		at(d)
		picked := req
		picked.Prefer = slot(other.ID).ID
		if got := resolveID(t, svc, picked); got != other.ID {
			t.Errorf("after %v: picked 1080p played %q, want %s", d, got, other.ID)
		}
	}
	at(failedUncachedTTL + time.Minute)
	primeSearchCache(t, svc, appleTVCaps()) // the first search has expired
	slot(best.ID)
}

func TestCombinedVersionsKeepsSlotWhenAllUncached(t *testing.T) {
	best, other := uncachedPair()
	svc, req, at := uncachedService(t, true)
	noteMiss(svc, req, best)
	noteMiss(svc, req, other)
	at(3 * time.Minute)
	_, menu := menuByLabel(t, svc, req)
	if got := menu["1080p"].Release.ID; got != best.ID {
		t.Fatalf("1080p = %q, want %s", got, best.ID)
	}
}

func TestCombinedVersionsUncachedPinKeepsSlot(t *testing.T) {
	best, _ := uncachedPair()
	svc, req, at := uncachedService(t, true)
	if _, err := svc.Pin(t.Context(), req.Title.Key, req.Title.Title, best, "keep"); err != nil {
		t.Fatal(err)
	}
	noteMiss(svc, req, best)
	at(3 * time.Minute)
	_, menu := menuByLabel(t, svc, req)
	if got := menu["1080p"].Release.ID; got != best.ID {
		t.Fatalf("1080p = %q, want the pinned %s", got, best.ID)
	}
}

func TestCombinedVersionsOffKeepsUncachedSlot(t *testing.T) {
	best, _ := uncachedPair()
	svc, req, at := uncachedService(t, false)
	noteMiss(svc, req, best)
	at(3 * time.Minute)
	_, menu := menuByLabel(t, svc, req)
	if got := menu["1080p"].Release.ID; got != best.ID {
		t.Fatalf("1080p = %q, want %s", got, best.ID)
	}
}

// localSlot waits for the saved menu to list want in the 1080p slot.
func localSlot(t *testing.T, svc *Service, req core.ResolveRequest, want string) {
	t.Helper()
	ctx := core.WithLocalResponse(t.Context())
	got := ""
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		versions, err := svc.VersionSlots(ctx, req, core.MaxVariants, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range versions {
			if v.Label == "1080p" {
				got = v.Release.ID
			}
		}
		if got == want {
			return
		}
	}
	t.Fatalf("saved menu 1080p = %q, want %s", got, want)
}

// pickUncached is a Vela pick of a listed release the debrid service turns out
// not to have.
func pickUncached(t *testing.T, ctx context.Context, svc *Service, req core.ResolveRequest, release core.Release) {
	t.Helper()
	req.Prefer, req.PreferredOnly = release.ID, true
	_, err := svc.Resolve(core.WithExactReleaseChoice(ctx, release), req)
	if err == nil || !svc.recentlyUncachedTorrent(release) {
		t.Fatalf("pick did not find %s uncached: %v", release.ID, err)
	}
}

func TestCombinedVersionsFailedPickRefreshesSavedMenu(t *testing.T) {
	best, other := uncachedPair()
	svc, req, _ := uncachedService(t, true)
	// The priming search found both cached; only the pick misses.
	svc.indexer.(uncachedIndexer).gone[best.ID] = true
	localSlot(t, svc, req, best.ID)
	ctx := core.WithIndexerPurpose(core.WithExplicitPlay(t.Context()), core.IndexerPurposePlayback)
	pickUncached(t, ctx, svc, req, best)
	localSlot(t, svc, req, other.ID)
}

// An exact open nobody pressed Play for, such as a queued item's preparation,
// leaves saved menus alone.
func TestCombinedVersionsBackgroundMissKeepsSavedMenu(t *testing.T) {
	best, _ := uncachedPair()
	svc, req, _ := uncachedService(t, true)
	svc.indexer.(uncachedIndexer).gone[best.ID] = true
	localSlot(t, svc, req, best.ID)
	pickUncached(t, core.WithIndexerPurpose(t.Context(), core.IndexerPurposePlayback), svc, req, best)
	svc.bgMu.Lock()
	defer svc.bgMu.Unlock()
	if len(svc.detailVariants) == 0 {
		t.Fatal("no saved menu")
	}
	for _, v := range svc.detailVariants {
		if v.until.IsZero() {
			t.Fatal("background miss expired a saved menu")
		}
	}
}
