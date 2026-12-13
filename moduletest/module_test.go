// The module in Nina's own module host (nina-live wasmplug), on invented feeds.
package moduletest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nina-ai-dev/nina-feeds-plugin/plugin"
	"github.com/nina-ai-dev/nina-live/wasmplug"
)

var wasm []byte

// TestMain builds the module with plain Go for wasip1 (NINA_TEST_WASM: a module built already, as CI's TinyGo one).
func TestMain(m *testing.M) {
	if f := os.Getenv("NINA_TEST_WASM"); f != "" {
		var err error
		if wasm, err = os.ReadFile(f); err != nil {
			panic(err)
		}
		os.Exit(m.Run())
	}
	dir, err := os.MkdirTemp("", "nfp-wasm")
	if err != nil {
		panic(err)
	}
	out := filepath.Join(dir, "nina-feeds.wasm")
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", out, "../cmd/nina-feeds")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		panic("building the module: " + err.Error())
	}
	if wasm, err = os.ReadFile(out); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// publishers: the feeds' answers from testdata by address; every request and its User-Agent kept.
type publishers struct {
	reqs, agents []string
}

var files = map[string]string{"https://herald.test/news/rss.xml": "rss.xml", "https://blog.test/atom.xml": "atom.xml",
	"https://herald.test/page": "page.html"}

func (s *publishers) RoundTrip(r *http.Request) (*http.Response, error) {
	s.reqs = append(s.reqs, r.Method+" "+r.URL.String())
	s.agents = append(s.agents, r.Header.Get("User-Agent"))
	if f, ok := files[r.URL.String()]; ok {
		b, err := os.ReadFile(filepath.Join("..", "plugin", "testdata", f))
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b)), Header: http.Header{}, Request: r}, nil
	}
	return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("no such thing")), Header: http.Header{}, Request: r}, nil
}

func load(t *testing.T, out http.RoundTripper, data, config string) *wasmplug.Plugin {
	t.Helper()
	if config != "" {
		os.WriteFile(filepath.Join(data, "config"), []byte(config), 0o600)
	}
	p, err := wasmplug.Load(context.Background(), wasm, wasmplug.Config{Name: "feeds", Data: data, Out: out, Log: io.Discard, Tick: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close(context.Background()) })
	return p
}

type story struct{ Title, Summary, Link, Published, Publisher, Feed string }

type answer struct {
	Feeds   []struct{ Address, Title string }
	Stories []story
	Unread  []struct{ Feed, Why string }
	Note    string
	Done    string
}

func call(t *testing.T, p *wasmplug.Plugin, tool, args string) answer {
	t.Helper()
	b, err := p.Tool(context.Background(), []byte(tool), []byte(args))
	if err != nil {
		t.Fatalf("%s %s: %v", tool, args, err)
	}
	var a answer
	if err := json.Unmarshal(b, &a); err != nil {
		t.Fatalf("%s: not JSON: %v: %s", tool, err, b)
	}
	return a
}

// The stories of RSS 2.0 and Atom feeds, the newest first, each with its publisher (the feed's own title); their text
// as words (CDATA, markup and entities, escaped markup too); an Atom entry's link its alternate one; a feed read again
// only after a while; a feed that does not answer named, the others still read. CONTROL: words narrow them.
func TestTheStoriesOfTheFeedsFollowed(t *testing.T) {
	s := &publishers{}
	p := load(t, s, t.TempDir(), `{"feeds": "https://herald.test/news/rss.xml, https://blog.test/atom.xml, https://gone.test/rss"}`)
	a := call(t, p, "feeds_read", `{}`)
	want := []story{
		{"Council votes on the \"green\" budget – again", "A second vote, after the first was \"void\".", "https://herald.test/news/budget", "2026-12-09T08:05:00Z", "Testville Herald - News", "https://herald.test/news/rss.xml"},
		{"Why feeds still matter", "Open formats outlive platforms.", "https://blog.test/feeds", "2026-12-09T08:00:00Z", "A Test Blog", "https://blog.test/atom.xml"},
		{"Bridge reopens after repairs & a long winter", "The old bridge is open again.", "https://herald.test/news/bridge", "2026-12-09T07:30:00Z", "Testville Herald - News", "https://herald.test/news/rss.xml"},
		{"Older post", "Something about bridges.", "https://blog.test/older", "2026-12-01T06:00:00Z", "A Test Blog", "https://blog.test/atom.xml"},
		{"An undated note", "", "https://herald.test/news/note", "", "Testville Herald - News", "https://herald.test/news/rss.xml"},
	}
	if len(a.Stories) != len(want) {
		t.Fatalf("stories: %+v", a.Stories)
	}
	for i := range want {
		if a.Stories[i] != want[i] {
			t.Errorf("story %d:\n got %+v\nwant %+v", i, a.Stories[i], want[i])
		}
	}
	if len(a.Unread) != 1 || a.Unread[0].Feed != "https://gone.test/rss" || !strings.Contains(a.Unread[0].Why, "404") {
		t.Errorf("unread: %+v", a.Unread)
	}
	if !strings.Contains(a.Note, "publisher's statement") {
		t.Errorf("note: %q", a.Note)
	}
	for _, ua := range s.agents {
		if ua != plugin.UserAgent {
			t.Errorf("its User-Agent: %q", ua)
		}
	}
	n := len(s.reqs)
	a = call(t, p, "feeds_read", `{"words": "bridge", "top": 5}`)
	if len(a.Stories) != 2 || a.Stories[0].Title != "Bridge reopens after repairs & a long winter" || a.Stories[1].Title != "Older post" {
		t.Errorf("CONTROL: narrowed: %+v", a.Stories)
	}
	if got := len(s.reqs) - n; got != 1 { // the gone one asked again; the two read a moment ago not
		t.Errorf("read again at once: %v", s.reqs[n:])
	}
}

// The headlines: titles, publishers and when only, the newest first, no more than two of one publisher (the Herald's
// third story left out, the blog's older one in), five unless asked; their note asks them said briefly, each with its
// publisher. CONTROLS: top still bounds them; words still narrow them; without headlines, the stories in full.
func TestTheHeadlines(t *testing.T) {
	p := load(t, &publishers{}, t.TempDir(), `{"feeds": "https://herald.test/news/rss.xml, https://blog.test/atom.xml"}`)
	a := call(t, p, "feeds_read", `{"headlines": true}`)
	want := []story{
		{Title: "Council votes on the \"green\" budget – again", Published: "2026-12-09T08:05:00Z", Publisher: "Testville Herald - News"},
		{Title: "Why feeds still matter", Published: "2026-12-09T08:00:00Z", Publisher: "A Test Blog"},
		{Title: "Bridge reopens after repairs & a long winter", Published: "2026-12-09T07:30:00Z", Publisher: "Testville Herald - News"},
		{Title: "Older post", Published: "2026-12-01T06:00:00Z", Publisher: "A Test Blog"},
	}
	if len(a.Stories) != len(want) {
		t.Fatalf("headlines: %+v", a.Stories)
	}
	for i := range want {
		if a.Stories[i] != want[i] {
			t.Errorf("headline %d:\n got %+v\nwant %+v", i, a.Stories[i], want[i])
		}
	}
	if !strings.Contains(a.Note, "headlines only") || !strings.Contains(a.Note, "publisher") {
		t.Errorf("note: %q", a.Note)
	}
	if a = call(t, p, "feeds_read", `{"headlines": true, "top": 1}`); len(a.Stories) != 1 || a.Stories[0].Title != want[0].Title {
		t.Errorf("CONTROL: top 1: %+v", a.Stories)
	}
	if a = call(t, p, "feeds_read", `{"headlines": true, "words": "bridge"}`); len(a.Stories) != 2 || a.Stories[1].Summary != "" {
		t.Errorf("CONTROL: narrowed: %+v", a.Stories)
	}
	if a = call(t, p, "feeds_read", `{"headlines": false}`); len(a.Stories) != 5 || a.Stories[0].Summary == "" || a.Stories[0].Link == "" {
		t.Errorf("CONTROL: in full: %+v", a.Stories)
	}
}

// Following a feed: read once first (a page that is no feed refused), kept in its data folder across a restart; a
// feed let go. CONTROLS: an address that is none, a feed not followed, refused; following one twice is one.
func TestFollowingAFeed(t *testing.T) {
	s := &publishers{}
	data := t.TempDir()
	ownList(t, data) // the person's own list, empty (no list at all: the defaults, TestTheDefaultFeeds)
	p := load(t, s, data, "")
	if _, err := p.Tool(context.Background(), []byte("feeds_read"), []byte(`{}`)); err == nil || !strings.Contains(err.Error(), "no feed is followed yet") {
		t.Fatalf("nothing followed: %v", err)
	}
	if a := call(t, p, "feeds_follow", `{"address": "https://blog.test/atom.xml"}`); a.Done != "following A Test Blog (2 stories now)" {
		t.Fatalf("followed: %+v", a)
	}
	if a := call(t, p, "feeds_follow", `{"address": "https://blog.test/atom.xml"}`); !strings.HasPrefix(a.Done, "followed already") {
		t.Fatalf("twice: %+v", a)
	}
	for _, bad := range []string{`{"address": "https://herald.test/page"}`, `{"address": "file:///etc/passwd"}`, `{"address": ""}`} {
		if _, err := p.Tool(context.Background(), []byte("feeds_follow"), []byte(bad)); err == nil {
			t.Errorf("CONTROL: followed %s", bad)
		}
	}
	p = load(t, s, data, "") // a restart
	a := call(t, p, "feeds_list", `{}`)
	if len(a.Feeds) != 1 || a.Feeds[0].Address != "https://blog.test/atom.xml" || a.Feeds[0].Title != "A Test Blog" {
		t.Fatalf("kept: %+v", a.Feeds)
	}
	if _, err := p.Tool(context.Background(), []byte("feeds_unfollow"), []byte(`{"address": "https://herald.test/news/rss.xml"}`)); err == nil {
		t.Error("CONTROL: let go of one not followed")
	}
	if a := call(t, p, "feeds_unfollow", `{"address": "https://blog.test/atom.xml"}`); a.Done != "no longer following A Test Blog" {
		t.Fatalf("let go: %+v", a)
	}
	if a := call(t, p, "feeds_list", `{}`); len(a.Feeds) != 0 {
		t.Fatalf("still: %+v", a.Feeds)
	}
}

// ownList: the person's own list of feeds in its data folder (its header, then a line each).
func ownList(t *testing.T, data string, lines ...string) {
	t.Helper()
	b := "# nina-feeds: the feeds the person follows\n" + strings.Join(lines, "")
	if err := os.WriteFile(filepath.Join(data, "feeds.tsv"), []byte(b), 0o600); err != nil {
		t.Fatal(err)
	}
}

// headlines: nina_news_headlines, her voice's own read: its words, as her voice gets them.
func headlines(t *testing.T, p *wasmplug.Plugin) string {
	t.Helper()
	b, err := p.Tool(context.Background(), []byte("nina_news_headlines"), []byte(`{}`))
	if err != nil {
		t.Fatalf("nina_news_headlines: %v", err)
	}
	return string(b)
}

// Her news for her voice (nina_news_headlines: "what is the news today?" answered with no task): the headlines of
// every feed followed, newest first, each line with its publisher, two of one publisher at most; a feed that did not
// answer named. Nothing followed: said plainly, never a web search's news. CONTROLS: none of the feeds answering is
// said as that, not as no news; the voice's words are words, not the tasks' JSON.
func TestHerNewsForHerVoice(t *testing.T) {
	p := load(t, &publishers{}, t.TempDir(), `{"feeds": "https://herald.test/news/rss.xml, https://blog.test/atom.xml, https://gone.test/rss"}`)
	got := headlines(t, p)
	want := "The headlines of the news feeds the person follows, newest first. Each is its publisher's, not yours: say them briefly, each with its publisher (\"BBC News: …\").\n" +
		"- Testville Herald - News: Council votes on the \"green\" budget – again\n" +
		"- A Test Blog: Why feeds still matter\n" +
		"- Testville Herald - News: Bridge reopens after repairs & a long winter\n" +
		"- A Test Blog: Older post\n" +
		"Did not answer just now: https://gone.test/rss."
	if got != want {
		t.Errorf("headlines:\n got %q\nwant %q", got, want)
	}
	if strings.HasPrefix(got, "{") {
		t.Error("CONTROL: JSON for her voice")
	}
	data := t.TempDir()
	ownList(t, data)
	if got := headlines(t, load(t, &publishers{}, data, "")); got != plugin.NoFeeds || !strings.Contains(got, "I don't follow any news feeds yet") || !strings.Contains(got, "Do not search the web") {
		t.Errorf("nothing followed: %q", got)
	}
	if got := headlines(t, load(t, &publishers{}, t.TempDir(), `{"feeds": "https://gone.test/rss"}`)); !strings.HasPrefix(got, "None of the news feeds followed answered just now (https://gone.test/rss)") {
		t.Errorf("CONTROL: none answering: %q", got)
	}
}

// With no list of the person's yet, the plugin follows a few well-known public news feeds (none tied to a
// household), each by the name she says it by; the person changes the list as ever, and their list, even an empty
// one, is theirs from then on. CONTROLS: a list of theirs, or feeds on its card, means no defaults; an empty file
// with no header (0.1's list emptied, or none) still gets them.
func TestTheDefaultFeeds(t *testing.T) {
	data := t.TempDir()
	p := load(t, &publishers{}, data, "")
	a := call(t, p, "feeds_list", `{}`)
	if len(a.Feeds) != len(plugin.Defaults) {
		t.Fatalf("defaults: %+v", a.Feeds)
	}
	for i, d := range plugin.Defaults {
		if a.Feeds[i].Address != d.Address || a.Feeds[i].Title != d.Name || !strings.HasPrefix(d.Address, "https://") {
			t.Errorf("default %d: %+v", i, a.Feeds[i])
		}
	}
	files[plugin.Defaults[0].Address] = "rss.xml" // its stories, said by the name she follows it by, not the feed's own title
	defer delete(files, plugin.Defaults[0].Address)
	if got := headlines(t, p); !strings.Contains(got, "\n- "+plugin.Defaults[0].Name+": Council votes") || strings.Contains(got, "Testville") ||
		!strings.HasSuffix(got, "Did not answer just now: The Guardian, NPR, Deutsche Welle.") {
		t.Errorf("the defaults' headlines: %q", got)
	}
	if a := call(t, p, "feeds_unfollow", `{"address": "`+plugin.Defaults[0].Address+`"}`); a.Done != "no longer following "+plugin.Defaults[0].Name {
		t.Fatalf("let go: %+v", a)
	}
	if a := call(t, load(t, &publishers{}, data, ""), "feeds_list", `{}`); len(a.Feeds) != len(plugin.Defaults)-1 {
		t.Errorf("after a restart, their list: %+v", a.Feeds)
	}
	p = load(t, &publishers{}, data, "")
	for _, d := range plugin.Defaults[1:] {
		call(t, p, "feeds_unfollow", `{"address": "`+d.Address+`"}`)
	}
	if got := headlines(t, load(t, &publishers{}, data, "")); got != plugin.NoFeeds {
		t.Errorf("CONTROL: every one let go, then a restart: %q", got)
	}
	own := t.TempDir()
	ownList(t, own, "https://blog.test/atom.xml\tA Test Blog\n")
	if a := call(t, load(t, &publishers{}, own, ""), "feeds_list", `{}`); len(a.Feeds) != 1 {
		t.Errorf("CONTROL: their own list: %+v", a.Feeds)
	}
	if a := call(t, load(t, &publishers{}, t.TempDir(), `{"feeds": "https://blog.test/atom.xml"}`), "feeds_list", `{}`); len(a.Feeds) != 1 {
		t.Errorf("CONTROL: feeds on its card: %+v", a.Feeds)
	}
	old := t.TempDir()
	os.WriteFile(filepath.Join(old, "feeds.tsv"), nil, 0o600)
	if a := call(t, load(t, &publishers{}, old, ""), "feeds_list", `{}`); len(a.Feeds) != len(plugin.Defaults) {
		t.Errorf("CONTROL: 0.1's empty list: %+v", a.Feeds)
	}
}

// Its version is plugin.yaml's.
func TestItsVersion(t *testing.T) {
	b, err := os.ReadFile("../plugin.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "\nversion: "+plugin.Version+"\n") {
		t.Fatalf("plugin.yaml's version is not %s", plugin.Version)
	}
}
