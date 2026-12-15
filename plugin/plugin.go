// Package plugin is Nina's feeds plugin: the news and blogs the person follows, read from their RSS or Atom feeds (no
// key, no account). It answers in the terms of her ontology's desk field (nina-narratives ontology/fields/desk.yaml):
// a feed, its stories, its publisher. A story is its publisher's statement, never a fact of hers: every story it gives
// names its publisher, so she can say whose it is. Following and leaving a feed are its deeds (her rules are asked
// first: its port, port.llp); the list of feeds followed is its own file in its data folder. Its news skill
// (nina_news_headlines) is her voice's own read: "what is the news today?" is answered by it, with no task.
package plugin

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// Version is plugin.yaml's (a test checks it against it).
const Version = "0.2.1"

// UserAgent names the client to the publishers (name, version, where it comes from).
const UserAgent = "nina-feeds-plugin/" + Version + " (+https://github.com/nina-ai-dev/nina-feeds-plugin)"

// Most: feeds followed at most; Stale: a feed read again only after this long (light on the publishers).
const (
	Most  = 40
	Stale = 10 * time.Minute
)

// Defaults: the feeds followed until the person changes the list (a follow, an unfollow, or the feeds on its card):
// well-known public news feeds, none tied to a household. Each with the name she says it by.
var Defaults = []struct{ Address, Name string }{
	{"https://feeds.bbci.co.uk/news/world/rss.xml", "BBC News"},
	{"https://www.theguardian.com/world/rss", "The Guardian"},
	{"https://feeds.npr.org/1004/rss.xml", "NPR"},
	{"https://rss.dw.com/rdf/rss-en-world", "Deutsche Welle"},
}

// NoFeeds: her words when nothing is followed (the person let every feed go): said plainly, never a web search's news.
const NoFeeds = "No news feed is followed. Say so plainly: \"I don't follow any news feeds yet.\" Offer to follow one " +
	"the person names. Do not search the web for the news instead."

// Host is Nina's facilities as the plugin uses them.
type Host interface {
	HTTP(req, o []byte) (status, n int, err error)
	JSON(doc []byte, path string, o []byte) (int, error)
	ConfigGet(o []byte) (int, error)
	DataGet(name string, o []byte) (int, error)
	DataSet(name string, b []byte) error
	Log(line string)
	Now() time.Time
}

// feed: one followed.
type feed struct {
	address, title string
}

// story: one of a feed's.
type story struct {
	title, summary, link, published string
	at                              time.Time
}

type read struct {
	at        time.Time
	publisher string
	stories   []story
}

type Plugin struct {
	H Host

	buf   []byte
	val   []byte
	feeds []feed
	read  map[string]read // the last reading of each feed
	out   []byte
}

const maxAnswer = 1 << 20

// file: the feeds followed (its header, then a line each: its address, a tab, its title). The header tells the
// person's list, even an empty one, from no list yet (a missing file reads as empty, as did 0.1's list emptied).
const (
	file   = "feeds.tsv"
	header = "# nina-feeds: the feeds the person follows"
)

// Start reads the feeds followed: its file, and those its card names (feeds: addresses, comma separated); with
// neither (no list of the person's yet), the Defaults.
func (p *Plugin) Start() error {
	p.buf, p.val, p.read = make([]byte, maxAnswer), make([]byte, 8<<10), map[string]read{}
	theirs := false
	if n, err := p.H.DataGet(file, p.buf); err == nil {
		theirs = strings.HasPrefix(string(p.buf[:n]), header)
		for _, line := range strings.Split(string(p.buf[:n]), "\n") {
			a, t, _ := strings.Cut(line, "\t")
			if a = strings.TrimSpace(a); address(a) {
				p.feeds = append(p.feeds, feed{a, strings.TrimSpace(t)})
			}
		}
	}
	if n, err := p.H.ConfigGet(p.buf); err == nil && n > 0 { // {"feeds": "https://…, https://…"}: her Settings' card
		for _, x := range strings.Split(p.arg(append([]byte(nil), p.buf[:n]...), "feeds"), ",") {
			if x = strings.TrimSpace(x); address(x) && p.find(x) < 0 {
				p.feeds = append(p.feeds, feed{address: x})
			}
		}
	}
	if !theirs && len(p.feeds) == 0 {
		for _, d := range Defaults {
			p.feeds = append(p.feeds, feed{d.Address, d.Name})
		}
	}
	return nil
}

// Tick: nothing on a schedule.
func (p *Plugin) Tick(time.Time) {}

// UI: no card of its own.
func (p *Plugin) UI(method, path string, body []byte) (int, []byte) {
	return 404, []byte("no route " + path)
}

// Tool: feeds_list, feeds_read, feeds_follow, feeds_unfollow.
func (p *Plugin) Tool(name string, args []byte) (string, error) {
	var err error
	switch name {
	case "feeds_list":
		err = p.list()
	case "feeds_read":
		err = p.stories(args)
	case "feeds_follow":
		err = p.follow(args)
	case "feeds_unfollow":
		err = p.unfollow(args)
	case "nina_news_headlines":
		err = p.headlines(args)
	default:
		return "", errors.New("no tool " + name)
	}
	if err != nil {
		p.H.Log("feeds: " + name + ": " + err.Error())
		return "", err
	}
	return string(p.out), nil
}

func address(s string) bool {
	return (strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")) && len(s) < 500 &&
		!strings.ContainsAny(s, " \t\n\"<>")
}

func (p *Plugin) find(a string) int {
	for i, f := range p.feeds {
		if f.address == a {
			return i
		}
	}
	return -1
}

// arg: a value of the arguments (a string unquoted; "": none).
func (p *Plugin) arg(args []byte, key string) string {
	n, err := p.H.JSON(args, key, p.val)
	if err != nil || string(p.val[:n]) == "null" {
		return ""
	}
	return strings.TrimSpace(string(p.val[:n]))
}

func (p *Plugin) number(args []byte, key string, def, most int) int {
	if n, err := strconv.Atoi(p.arg(args, key)); err == nil && n > 0 {
		return min(n, most)
	}
	return def
}

// list: feeds_list → {"feeds": [{address, title}]}.
func (p *Plugin) list() error {
	o := append(p.out[:0], `{"feeds":[`...)
	for i, f := range p.feeds {
		if i > 0 {
			o = append(o, ',')
		}
		o = appendStr(append(o, `{"address":`...), f.address)
		if f.title != "" {
			o = appendStr(append(o, `,"title":`...), f.title)
		}
		o = append(o, '}')
	}
	p.out = append(o, ']', '}')
	return nil
}

// fetch: a feed read (again only when its last reading is older than Stale): its publisher and its stories.
func (p *Plugin) fetch(a string) (read, error) {
	if r, ok := p.read[a]; ok && p.H.Now().Sub(r.at) < Stale {
		return r, nil
	}
	st, n, err := p.H.HTTP([]byte("GET "+a+"\nUser-Agent: "+UserAgent+"\nAccept: application/rss+xml, application/atom+xml, application/xml, text/xml\n\n"), p.buf)
	if err != nil {
		return read{}, errors.New(a + " did not answer: " + err.Error())
	}
	if st != 200 {
		return read{}, errors.New(a + " answered " + strconv.Itoa(st))
	}
	r, err := parse(p.buf[:n])
	if err != nil {
		return read{}, errors.New(a + ": " + err.Error())
	}
	r.at = p.H.Now()
	p.read[a] = r
	return r, nil
}

// parse: an RSS or Atom document's publisher (its title) and its stories (at most 50).
func parse(doc []byte) (read, error) {
	items := elements(doc, "item", 50)
	atom := false
	if len(items) == 0 {
		items, atom = elements(doc, "entry", 50), true
	}
	head := doc
	for _, m := range []string{"<item", "<entry"} {
		if i := strings.Index(string(head), m); i >= 0 {
			head = head[:i]
		}
	}
	r := read{publisher: first(head, "title")}
	if r.publisher == "" && len(items) == 0 {
		return read{}, errors.New("not an RSS or Atom feed")
	}
	for _, it := range items {
		s := story{title: first(it.inner, "title")}
		if atom {
			for _, l := range elements(it.inner, "link", 8) {
				if rel := attr(l.tag, "rel"); rel == "" || rel == "alternate" {
					s.link = attr(l.tag, "href")
					break
				}
			}
			s.summary = first(it.inner, "summary")
			if s.summary == "" {
				s.summary = first(it.inner, "content")
			}
			s.published = first(it.inner, "published")
			if s.published == "" {
				s.published = first(it.inner, "updated")
			}
		} else {
			s.link = first(it.inner, "link")
			s.summary = first(it.inner, "description")
			s.published = first(it.inner, "pubDate")
			if s.published == "" {
				s.published = first(it.inner, "date") // dc:date (RSS 1.0)
			}
		}
		s.at = when(s.published)
		if s.title == "" && s.summary == "" {
			continue
		}
		r.stories = append(r.stories, s)
	}
	return r, nil
}

// when: a feed's date (RFC 1123 as RSS writes it, RFC 3339 as Atom does); zero when it does not read.
func when(s string) time.Time {
	for _, f := range []string{time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST",
		"2 Jan 2006 15:04:05 -0700", time.RFC3339} {
		if t, err := time.Parse(f, strings.TrimSpace(s)); err == nil {
			return t
		}
	}
	return time.Time{}
}

// stories: feeds_read {"feed": an address (none: every feed followed), "words", "top", "headlines"} → {"stories":
// [{title, summary, link, published, publisher, feed}], "unread": [{feed, why}], "note"}: the newest first. Headlines:
// the news in brief: a title, its publisher and when, no more than two of one publisher, five unless asked otherwise.
func (p *Plugin) stories(args []byte) error {
	which := p.feeds
	if a := p.arg(args, "feed"); a != "" {
		if !address(a) {
			return errors.New("feed: a feed's address (feeds_list)")
		}
		which = []feed{{address: a}}
		if i := p.find(a); i >= 0 {
			which = p.feeds[i : i+1]
		}
	}
	if len(which) == 0 {
		return errors.New("no feed is followed yet: feeds_follow one (a news site's RSS or Atom address)")
	}
	words := strings.ToLower(p.arg(args, "words"))
	headlines := p.arg(args, "headlines") == "true"
	top := p.number(args, "top", 10, 30)
	if headlines {
		top = p.number(args, "top", 5, 10)
	}
	type told struct {
		story
		publisher, feed string
	}
	var all []told
	o := append(p.out[:0], `{"stories":[`...)
	var unread [][2]string
	for _, f := range which {
		r, err := p.fetch(f.address)
		if err != nil {
			unread = append(unread, [2]string{f.address, err.Error()})
			continue
		}
		pub := firstNonEmpty(f.title, r.publisher) // the name it was followed by (a default's own), else the feed's
		for _, s := range r.stories {
			if words != "" && !strings.Contains(strings.ToLower(s.title+" "+s.summary), words) {
				continue
			}
			all = append(all, told{s, pub, f.address})
		}
	}
	for i := 1; i < len(all); i++ { // the newest first (an undated story after the dated ones, in its feed's order)
		for j := i; j > 0 && all[j].at.After(all[j-1].at); j-- {
			all[j], all[j-1] = all[j-1], all[j]
		}
	}
	if headlines { // no more than two of one publisher: the news, not one paper's front page
		per, kept := map[string]int{}, all[:0]
		for _, s := range all {
			if per[s.publisher] < 2 {
				per[s.publisher]++
				kept = append(kept, s)
			}
		}
		all = kept
	}
	for i, s := range all {
		if i == top {
			break
		}
		if i > 0 {
			o = append(o, ',')
		}
		o = appendStr(append(o, `{"title":`...), s.title)
		if headlines {
			if !s.at.IsZero() {
				o = appendStr(append(o, `,"published":`...), s.at.UTC().Format(time.RFC3339))
			}
			o = append(appendStr(append(o, `,"publisher":`...), s.publisher), '}')
			continue
		}
		if s.summary != "" && s.summary != s.title {
			o = appendStr(append(o, `,"summary":`...), clip(s.summary, 300))
		}
		if s.link != "" {
			o = appendStr(append(o, `,"link":`...), s.link)
		}
		if !s.at.IsZero() {
			o = appendStr(append(o, `,"published":`...), s.at.UTC().Format(time.RFC3339))
		}
		o = appendStr(append(o, `,"publisher":`...), s.publisher)
		o = appendStr(append(o, `,"feed":`...), s.feed)
		o = append(o, '}')
	}
	o = append(o, ']')
	if len(unread) > 0 {
		o = append(o, `,"unread":[`...)
		for i, u := range unread {
			if i > 0 {
				o = append(o, ',')
			}
			o = appendStr(append(o, `{"feed":`...), u[0])
			o = appendStr(append(o, `,"why":`...), u[1])
			o = append(o, '}')
		}
		o = append(o, ']')
	}
	note := "each story is its publisher's statement: say whose it is (\"the BBC reports…\"), never as a fact of yours"
	if headlines {
		note = "the headlines only: say them briefly, each with its publisher (\"the BBC: …\"), never as facts of yours; more of one only when the person asks"
	}
	o = appendStr(append(o, `,"note":`...), note)
	p.out = append(o, '}')
	return nil
}

// follow: feeds_follow {"address"}: a feed followed (read once first: it must be one), kept in its file.
func (p *Plugin) follow(args []byte) error {
	a := p.arg(args, "address")
	if !address(a) {
		return errors.New("address: a feed's http(s) address (a news site's RSS or Atom)")
	}
	if p.find(a) >= 0 {
		p.done("followed already: " + a)
		return nil
	}
	if len(p.feeds) >= Most {
		return errors.New("already " + strconv.Itoa(Most) + " feeds followed: let one go first")
	}
	r, err := p.fetch(a)
	if err != nil {
		return err
	}
	p.feeds = append(p.feeds, feed{a, r.publisher})
	if err := p.save(); err != nil {
		p.feeds = p.feeds[:len(p.feeds)-1]
		return err
	}
	p.done("following " + firstNonEmpty(r.publisher, a) + " (" + strconv.Itoa(len(r.stories)) + " stories now)")
	return nil
}

// unfollow: feeds_unfollow {"address"}: a feed no longer followed.
func (p *Plugin) unfollow(args []byte) error {
	a := p.arg(args, "address")
	i := p.find(a)
	if i < 0 {
		return errors.New("address: not a feed followed (feeds_list)")
	}
	f := p.feeds[i]
	p.feeds = append(p.feeds[:i:i], p.feeds[i+1:]...)
	if err := p.save(); err != nil {
		p.feeds = append(p.feeds[:i], append([]feed{f}, p.feeds[i:]...)...)
		return err
	}
	delete(p.read, a)
	p.done("no longer following " + firstNonEmpty(f.title, a))
	return nil
}

func (p *Plugin) save() error {
	b := []byte(header + "\n")
	for _, f := range p.feeds {
		b = append(append(append(append(b, f.address...), '\t'), strings.ReplaceAll(strings.ReplaceAll(f.title, "\t", " "), "\n", " ")...), '\n')
	}
	return p.H.DataSet(file, b)
}

func (p *Plugin) done(what string) {
	p.out = append(appendStr(append(p.out[:0], `{"done":`...), what), '}')
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// headlines: nina_news_headlines {"top"}: her news skill, her voice's own read. The headlines of every feed followed
// as words for her to say (her provider formats them: nina-live app/skills.go): a title each with its publisher, the
// newest first, no more than two of one publisher; the feeds that did not answer named; none followed: NoFeeds.
func (p *Plugin) headlines(args []byte) error {
	if len(p.feeds) == 0 {
		p.out = append(p.out[:0], NoFeeds...)
		return nil
	}
	top := p.number(args, "top", 5, 10)
	type line struct {
		title, publisher string
		at               time.Time
	}
	var all []line
	var unread []string
	for _, f := range p.feeds {
		r, err := p.fetch(f.address)
		if err != nil {
			unread = append(unread, firstNonEmpty(f.title, f.address))
			continue
		}
		pub := firstNonEmpty(f.title, r.publisher)
		for _, s := range r.stories {
			if s.title != "" {
				all = append(all, line{s.title, pub, s.at})
			}
		}
	}
	for i := 1; i < len(all); i++ { // the newest first (undated after the dated, in their feed's order)
		for j := i; j > 0 && all[j].at.After(all[j-1].at); j-- {
			all[j], all[j-1] = all[j-1], all[j]
		}
	}
	o := p.out[:0]
	per, n := map[string]int{}, 0
	for _, l := range all {
		if n == top {
			break
		}
		if per[l.publisher] == 2 {
			continue
		}
		per[l.publisher]++
		n++
		if n == 1 {
			o = append(o, "The headlines of the news feeds the person follows, newest first. Each is its publisher's, "+
				"not yours: say them briefly, each with its publisher (\"BBC News: …\").\n"...)
		}
		o = append(append(append(append(o, "- "...), l.publisher...), ": "...), firstLine(l.title)...)
		o = append(o, '\n')
	}
	switch {
	case n == 0 && len(unread) > 0:
		o = append(o, "None of the news feeds followed answered just now ("+strings.Join(unread, ", ")+"). Say so; do "+
			"not pass off a web search as their news."...)
	case n == 0:
		o = append(o, "The news feeds followed have no stories just now. Say so."...)
	case len(unread) > 0:
		o = append(o, "Did not answer just now: "+strings.Join(unread, ", ")+"."...)
	}
	p.out = []byte(strings.TrimRight(string(o), "\n"))
	return nil
}
