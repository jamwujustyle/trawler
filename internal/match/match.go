package match

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jamwujustyle/trawler/internal/job"
	"github.com/jamwujustyle/trawler/internal/profile"
)

type Result struct {
	Match   bool
	Score   int
	Reason  string
	Labels  []string
	Warning string
}

func reject(format string, args ...any) Result {
	return Result{Reason: fmt.Sprintf(format, args...)}
}

// Screen applies the checks that need only the listing, so postings that
// fail them never cost a detail request. It returns the reason to reject,
// or "" when the posting should be read in full.
func Screen(j job.Job, p *profile.Profile, now time.Time) string {
	title := j.Title
	if term, ok := p.ExcludeTitles.First(title); ok {
		return "title: " + term
	}
	if _, ok := p.RoleTitles.First(title); !ok {
		if !j.MultiRole {
			return "not an engineering title"
		}
		if _, ok := p.RoleTitles.First(job.Truncate(j.Description, 800)); !ok {
			return "not an engineering title"
		}
	}
	if !j.PostedAt.IsZero() && now.Sub(j.PostedAt) > time.Duration(p.MaxAgeDays)*24*time.Hour {
		return fmt.Sprintf("older than %d days", p.MaxAgeDays)
	}
	switch j.Employment {
	case job.Internship:
		return "internship"
	case job.FullTime:
		if !p.IncludeFullTime {
			return "full-time"
		}
	}
	if remote(j) == job.RemoteNo {
		return "not remote"
	}
	place, label := Locate(j, p)
	if place == PlaceExcluded {
		return "location: " + job.Truncate(label, 80)
	}
	if len(j.TimezoneOffsets) > 0 && !nearOffset(j.TimezoneOffsets, p.UTCOffset) {
		return "timezones exclude yours"
	}
	if pay := statedPay(j); pay > 0 && p.MinHourlyUSD > 0 && pay < p.MinHourlyUSD {
		return fmt.Sprintf("pay about $%.0f/h, below your floor", pay)
	}
	return ""
}

// Evaluate decides whether a fully loaded posting is worth sending.
func Evaluate(j job.Job, p *profile.Profile, now time.Time) Result {
	if reason := Screen(j, p, now); reason != "" {
		return reject("%s", reason)
	}
	text := j.Title + "\n" + j.Description
	if quote, ok := restriction(text, p); ok {
		return reject("says: %s", quote)
	}

	titleHits := p.Keywords.Match(j.Title)
	descHits := without(p.Keywords.Match(j.Description), titleHits)
	if len(titleHits)+len(descHits) == 0 {
		return reject("no stack keywords")
	}

	var r Result
	r.Score = 3*min(len(titleHits), 2) + min(len(descHits), 5)
	r.Labels = append(r.Labels, "stack: "+strings.Join(first(append(titleHits, descHits...), 6), ", "))

	switch j.Employment {
	case job.Contract, job.Freelance, job.PartTime:
		r.Score += 3
		r.Labels = append(r.Labels, string(j.Employment))
	case job.FullTime:
		r.Labels = append(r.Labels, "full-time")
	}
	if j.Employment != job.Contract && j.Employment != job.Freelance && reContractText.MatchString(text) {
		r.Score += 2
		r.Labels = append(r.Labels, "contract mentioned")
	}

	place, label := Locate(j, p)
	r.Score += placeScore[place]
	r.Labels = append(r.Labels, label)
	if place != PlaceWorldwide && place != PlaceHome && reWorldwideText.MatchString(text) {
		r.Score += 2
		r.Labels = append(r.Labels, "worldwide mentioned")
	}
	if reAsync.MatchString(text) {
		r.Score++
		r.Labels = append(r.Labels, "async")
	}
	if quote, ok := caution(text); ok {
		r.Score -= 2
		r.Warning = quote
	}

	if r.Score < p.MinScore {
		return reject("score %d below %d", r.Score, p.MinScore)
	}
	r.Match = true
	return r
}

type Place int

const (
	PlaceExcluded Place = iota
	PlaceUnknown
	PlaceRegion
	PlaceTimezone
	PlaceWorldwide
	PlaceHome
)

var placeScore = map[Place]int{PlaceUnknown: 0, PlaceRegion: 1, PlaceTimezone: 2, PlaceWorldwide: 3, PlaceHome: 4}

// Locate classifies where a posting accepts people from, using the location
// field and then the title, and returns a short label for the message.
func Locate(j job.Job, p *profile.Profile) (Place, string) {
	place, label := classify(j.Location, p)
	if place == PlaceExcluded || place == PlaceUnknown {
		if tp, tl := classify(j.Title, p); tp >= PlaceRegion {
			return tp, tl
		}
	}
	return place, label
}

var (
	reTZRange = regexp.MustCompile(`(?i)(?:utc|gmt)\s*([+-]\s*\d{1,2}(?:[:.]\d{2})?)?\s*(?:to|-|–|—|and|through|until)\s*(?:utc|gmt)?\s*([+-]\s*\d{1,2}(?:[:.]\d{2})?)`)
	reFiller  = regexp.MustCompile(`(?i)\b(?:fully|remote(?:ly)?|work\s+from\s+home|wfh|home[- ]?based|distributed|telecommute|job|position|role|only|first|friendly|or|and|in|the|based|locations?|flexible|n/?a|tbd)\b`)
	reNoise   = regexp.MustCompile(`[\p{P}\p{S}\p{N}\s]+`)
)

func classify(text string, p *profile.Profile) (Place, string) {
	t := strings.TrimSpace(strings.ReplaceAll(text, "−", "-"))
	if t == "" {
		return PlaceUnknown, "location not stated"
	}
	if term, ok := p.HomeTerms.First(t); ok {
		return PlaceHome, "lists " + term
	}
	if _, ok := p.WorldwideTerms.First(t); ok {
		return PlaceWorldwide, "worldwide"
	}
	if m := reTZRange.FindStringSubmatch(t); m != nil {
		lo, hi := offset(m[1]), offset(m[2])
		if lo > hi {
			lo, hi = hi, lo
		}
		label := fmt.Sprintf("UTC%+g to UTC%+g", lo, hi)
		if p.UTCOffset >= lo-2 && p.UTCOffset <= hi+2 {
			return PlaceTimezone, label
		}
		return PlaceExcluded, label
	}
	if term, ok := p.RegionTerms.First(t); ok {
		return PlaceRegion, "region: " + term + " (check where they hire)"
	}
	if strings.TrimSpace(reNoise.ReplaceAllString(reFiller.ReplaceAllString(t, " "), "")) == "" {
		return PlaceUnknown, "location not stated"
	}
	return PlaceExcluded, t
}

func offset(s string) float64 {
	s = strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), ":", ".")
	if s == "" {
		return 0
	}
	v, err := strconv.ParseFloat(strings.TrimPrefix(s, "+"), 64)
	if err != nil {
		return 0
	}
	if strings.Contains(s, ".") {
		whole := float64(int(v))
		v = whole + (v-whole)*100/60
	}
	return v
}

func nearOffset(offsets []float64, mine float64) bool {
	for _, o := range offsets {
		if o-mine <= 2 && mine-o <= 2 {
			return true
		}
	}
	return false
}

var (
	reRemoteText = regexp.MustCompile(`(?i)\b(?:remote|anywhere|worldwide|distributed|home[- ]?based|wfh|work\s+from\s+home)\b`)
	reOfficeText = regexp.MustCompile(`(?i)\b(?:hybrid|on[- ]?site|in[- ]office|office[- ]based)\b`)
)

func remote(j job.Job) job.Remote {
	if j.Remote != job.RemoteUnknown {
		return j.Remote
	}
	where := j.Location + " " + j.Title
	switch {
	case reRemoteText.MatchString(where):
		return job.RemoteYes
	case reOfficeText.MatchString(where):
		return job.RemoteNo
	}
	return job.RemoteUnknown
}

func statedPay(j job.Job) float64 {
	if j.PayMaxHourly > 0 {
		return j.PayMaxHourly
	}
	return j.PayMinHourly
}

const places = `(?:the\s+)?(?:u\.?s\.?a?\.?|united\s+states|america|north\s+america|the\s+americas|canada|u\.?k\.?|united\s+kingdom|great\s+britain|britain|england|e\.?u\.?|european\s+union|eea|european\s+economic\s+area|europe|schengen|germany|france|spain|portugal|poland|netherlands|ireland|italy|sweden|denmark|norway|finland|switzerland|austria|belgium|czech(?:\s+republic|ia)?|romania|greece|hungary|bulgaria|croatia|estonia|latvia|lithuania|brazil|mexico|argentina|colombia|latam|latin\s+america|india|australia|new\s+zealand|singapore|japan|israel|south\s+africa|philippines)\b`

var restrictions = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:must|need(?:s)?\s+to|required\s+to|have\s+to|should)\s+(?:currently\s+|already\s+|permanently\s+)?(?:be\s+)?(?:based|located|resid(?:e|ent|ing)|living|live|domiciled)\s+(?:in|within)\s+` + places),
	regexp.MustCompile(`(?i)\b(?:only|exclusively)\s+(?:open|available|hiring|hire|accept(?:ing)?|consider(?:ing)?)\s+(?:to\s+)?(?:candidates|applicants|people|residents|talent|those)?\s*(?:who\s+(?:are|live)\s+)?(?:based|located|resid(?:e|ent|ing)|living)?\s*(?:in|within|from)\s+` + places),
	regexp.MustCompile(`(?i)\b(?:open|available)\s+(?:only\s+)?to\s+(?:candidates|applicants|residents|people)\s+(?:who\s+are\s+)?(?:based|located|resid(?:ing|ent)|living)\s+(?:in|within)\s+` + places),
	regexp.MustCompile(`(?i)\b(?:right|authori[sz]ed|authori[sz]ation|eligible|eligibility|legally\s+able|permitted|permission)\s+to\s+work\s+(?:in|within|for)\s+` + places),
	regexp.MustCompile(`(?i)\b(?:work(?:ing)?\s+(?:permit|visa|authori[sz]ation)|residence\s+permit|citizenship|passport)\s+(?:in|for|of|from)\s+` + places),
	regexp.MustCompile(`(?i)\b(?:u\.?s\.?|e\.?u\.?|u\.?k\.?|american|european|british|canadian)\s+(?:work\s+(?:permit|visa|authori[sz]ation)|citizens?(?:hip)?|passport|residen(?:cy|ts?)\s+only)\b`),
	regexp.MustCompile(`(?i)\bW-?2\s+(?:employee|employment|position|role|only|basis)|\b1099\s+(?:contract|contractor|basis|position|role)`),
	regexp.MustCompile(`(?i)\bsecurity\s+clearance\b|\bclearance\s+(?:is\s+)?required\b|\bTS/SCI\b`),
}

var cautions = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:countries|locations)\s+where\s+(?:we|our\s+\w+)\s+(?:have|has|can|are\s+able)`),
	regexp.MustCompile(`(?i)\bwe\s+(?:can\s+|are\s+able\s+to\s+)?only\s+hire\s+in\b`),
	regexp.MustCompile(`(?i)\b(?:EST|EDT|PST|PDT|CST|CDT|ET|PT|US|Eastern|Pacific|Central)\s+(?:business\s+|working\s+)?(?:hours|time\s*zones?)\b`),
}

var (
	reContractText  = regexp.MustCompile(`(?i)\b(?:independent\s+contractors?|contractor\s+(?:role|position|basis|agreement|relationship)|contract\s+(?:role|position|basis|work|engagement|to\s+hire)|b2b\s+contract|on\s+a\s+contract|as\s+a\s+contractor|freelanc(?:e|er|ers|ing))\b`)
	reWorldwideText = regexp.MustCompile(`(?i)\b(?:anywhere\s+in\s+the\s+world|work\s+from\s+anywhere|from\s+any\s+country|in\s+any\s+country|all\s+countries|fully\s+distributed|globally\s+distributed|hire\s+(?:globally|worldwide|anywhere))\b`)
	reAsync         = regexp.MustCompile(`(?i)\basync(?:hronous(?:ly)?)?\b`)
)

func restriction(text string, p *profile.Profile) (string, bool) {
	for _, re := range restrictions {
		for _, m := range re.FindAllStringIndex(text, -1) {
			window := text[m[0]:min(len(text), m[1]+60)]
			if _, ok := p.HomeTerms.First(window); ok {
				continue
			}
			if _, ok := p.WorldwideTerms.First(window); ok {
				continue
			}
			return quote(text, m[0], m[1]), true
		}
	}
	return "", false
}

func caution(text string) (string, bool) {
	for _, re := range cautions {
		if m := re.FindStringIndex(text); m != nil {
			return quote(text, m[0], m[1]), true
		}
	}
	return "", false
}

// quote returns the sentence around text[start:end], clipped to a length
// that fits a chat message.
func quote(text string, start, end int) string {
	from := strings.LastIndexAny(text[:start], ".!?\n") + 1
	to := end
	if i := strings.IndexAny(text[end:], ".!?\n"); i >= 0 {
		to = end + i + 1
	} else {
		to = len(text)
	}
	s := strings.Join(strings.Fields(text[from:to]), " ")
	if len([]rune(s)) > 180 {
		s = strings.Join(strings.Fields(text[max(start-60, from):min(end+60, to)]), " ")
		s = "…" + job.Truncate(s, 178)
	}
	return s
}

func without(xs, drop []string) []string {
	var out []string
	for _, x := range xs {
		found := false
		for _, d := range drop {
			if d == x {
				found = true
				break
			}
		}
		if !found {
			out = append(out, x)
		}
	}
	return out
}

func first(xs []string, n int) []string {
	if len(xs) > n {
		return xs[:n]
	}
	return xs
}
