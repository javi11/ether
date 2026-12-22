package resolver

import (
	"slices"
	"strings"

	"github.com/braedonsaunders/ether/internal/core"
	"github.com/braedonsaunders/ether/internal/releaseparse"
	"github.com/braedonsaunders/ether/internal/releasepolicy"
)

// The tiers of languageCoverage, spaced above any score within one tier.
const (
	coverageLacksFirst   = 0       // known to lack the first wanted language
	coverageUnknownAudio = 1 << 16 // a bare DUAL or MULTi
	coverageHasFirst     = 2 << 16
)

// coverageOptions is what preferLanguageCoverage keeps from the request
// besides the languages it counts.
type coverageOptions struct {
	// first is ranking's first wanted language. It differs from the
	// viewer's own when a profile sets one.
	first          string
	preferOriginal bool
	// codec is a video codec the client asked for.
	codec      string
	backingOff bool // every Usenet provider is backing off
}

// resolutionPick is the release a resolution slot offers: the first in ranked
// that fits. With resolver.combinedVersions on, torrents just found uncached
// are passed over, except the owner's pin, unless nothing else fits.
func (s *Service) resolutionPick(slot versionSlot, ranked []candidate, title *core.Title) core.Release {
	combined := s.resolverCfg().CombinedVersions
	pinID := ""
	if combined && title != nil {
		if pin, ok := s.PinFor(title.Key); ok {
			pinID = pin.Release.ID
		}
	}
	var fallback core.Release
	for _, c := range ranked {
		r := c.rel
		if !slot.matchesResolution(r.Info) {
			continue
		}
		if !combined || (pinID != "" && r.ID == pinID) || !s.recentlyUncachedTorrent(r) {
			return r
		}
		if fallback.ID == "" {
			fallback = r
		}
	}
	return fallback
}

// applyLanguageCoverage is preferLanguageCoverage for one request. It
// returns cands unchanged when resolver.combinedVersions is off.
func (s *Service) applyLanguageCoverage(req core.ResolveRequest, profile core.QualityProfile, cands []candidate, pinID string) []candidate {
	langs := s.combinedLanguages(profile, req.User)
	if len(langs) == 0 {
		return cands
	}
	original := titleOriginalLanguage(req.Title)
	opts := coverageOptions{
		preferOriginal: original != "" && releasepolicy.PrefersOriginalAudio(profile, req.User),
		codec:          req.PreferVideoCodec,
		backingOff:     s.usenetBackingOff(),
	}
	if wanted := normalizeWantedLanguages(wantedAudio(profile, req.User, s.catalogLanguage())); len(wanted) > 0 {
		opts.first = wanted[0]
	}
	return s.preferLanguageCoverage(cands, langs, original, pinID, opts)
}

// preferLanguageCoverage puts, among releases of one resolution that are
// equally acceptable, the one languageCoverage scores highest first.
// Candidates only trade the places their own group already holds, so
// resolutions never swap. The pinned release stays put and ties keep their rank. It returns a
// new slice and records each candidate's coverage, so that later
// equivalence checks do not swap in a release with fewer languages.
func (s *Service) preferLanguageCoverage(ordered []candidate, langs []string, original, pinID string, opts coverageOptions) []candidate {
	out := slices.Clone(ordered)
	// Failover moves a torrent just found uncached behind the rest, so it
	// trades places only with others like it.
	uncached := make(map[string]bool)
	for i := range out {
		out[i].coverage = s.languageCoverage(out[i].rel, langs, original, opts.first)
		uncached[out[i].rel.ID] = s.recentlyUncachedTorrent(out[i].rel)
	}
	grouped := make([]bool, len(out))
	for i := range out {
		if grouped[i] || (pinID != "" && out[i].rel.ID == pinID) {
			continue
		}
		slots := []int{i}
		members := []candidate{out[i]}
		for j := i + 1; j < len(out); j++ {
			if grouped[j] || (pinID != "" && out[j].rel.ID == pinID) ||
				uncached[out[i].rel.ID] != uncached[out[j].rel.ID] || !sameCoverageGroup(out[i], out[j], opts) {
				continue
			}
			grouped[j] = true
			slots = append(slots, j)
			members = append(members, out[j])
		}
		slices.SortStableFunc(members, func(a, b candidate) int { return b.coverage - a.coverage })
		for n, slot := range slots {
			out[slot] = members[n]
		}
	}
	return out
}

// sameCoverageGroup reports releases that may trade places for language
// coverage: one resolution and cut, and equally acceptable to the profile
// and device.
//
// trackPreference mostly records whether the first wanted language is
// declared outright. Comparing it would keep a dual-language release whose
// copy of that language is only implied (MULTi.ITALIAN on an English title)
// behind a single-language one. languageCoverage ranks the first languages
// ahead of the count instead, so a release not known to have ranking's first
// language never passes one that has it. A viewer who prefers original audio
// keeps the field: there it says how sure we are that the original track is present.
func sameCoverageGroup(a, b candidate, opts coverageOptions) bool {
	if !opts.preferOriginal {
		a.trackPreference, b.trackPreference = 0, 0
	}
	x, y := a.rel.Info, b.rel.Info
	if !sameDevicePreferenceBand(a, b, false) || x.ResolutionTier() != y.ResolutionTier() ||
		x.Edition != y.Edition || releaseparse.IsStereo(x.Stereo3D) != releaseparse.IsStereo(y.Stereo3D) ||
		a.videoPenalty != b.videoPenalty || a.fallback != b.fallback || a.belowScore != b.belowScore ||
		a.identityConflict != b.identityConflict || a.yearGuessed != b.yearGuessed || a.starved != b.starved {
		return false
	}
	if opts.codec != "" && strings.EqualFold(x.VideoCodec, opts.codec) != strings.EqualFold(y.VideoCodec, opts.codec) {
		return false
	}
	return !opts.backingOff || (protocolOf(a.rel) == core.ProtocolUsenet) == (protocolOf(b.rel) == core.ProtocolUsenet)
}

// languageCoverage scores rel's audio: a release with ranking's first
// language (else langs[0]) beats one whose languages are unknown, which beats
// one without it. Known releases then rank by having the viewer's first
// language, then by how many of langs they have.
func (s *Service) languageCoverage(rel core.Release, langs []string, original, first string) int {
	// A bare DUAL or MULTi does not say which languages it carries, so
	// without a probe or an indexer language it is unknown. The version label
	// still assumes the original language.
	if len(s.probedAudioLanguagesFor(rel)) == 0 && rel.SourceLanguage == "" && unnamedMultiAudio(rel.Info) {
		return coverageUnknownAudio
	}
	if first == "" {
		first = langs[0]
	}
	audio := s.releaseAudioLanguages(rel, original)
	const viewerFirst = 1 << 8 // above any count of languages
	score := coverageLacksFirst
	if languageCovered(audio, first) {
		score = coverageHasFirst
	}
	if languageCovered(audio, langs[0]) {
		score += viewerFirst
	}
	for _, lang := range langs {
		if languageCovered(audio, lang) {
			score++
		}
	}
	return score
}

// unnamedMultiAudio reports a release tagged DUAL or MULTi that names no
// language.
func unnamedMultiAudio(info core.ReleaseInfo) bool {
	tagged := false
	for _, l := range info.Languages {
		switch l {
		case releaseparse.LanguageDual, releaseparse.LanguageMulti:
			tagged = true
		case "":
		default:
			return false
		}
	}
	return tagged
}
