# nina-feeds-plugin

The news and blogs a person follows, for [Nina](https://github.com/nina-ai-dev/nina-live): read from their RSS or
Atom feeds. No key, no account. Every story names its publisher: it is the publisher's statement, and she says whose
it is ("the Herald reports…"), never as a fact of her own.

Built *ontology first* (nina-narratives `methodology/ONTOLOGY-FIRST.md`): her desk field (`ontology/fields/desk.yaml`)
has feeds, stories and publishers; this plugin answers in its terms.

| Tool | The field's operation | Answer |
|---|---|---|
| `feeds_list` | list feeds (read) | each feed's address and its publisher |
| `feeds_read {feed, words, top}` | read stories (read) | the newest first: title, summary, link, published, publisher, feed; the feeds that did not answer |
| `feeds_read {headlines: true}` | read stories (read) | the news in brief: title, publisher and when; five, no more than two of one publisher |
| `feeds_follow {address}` | follow a feed (a deed: her rules are asked first) | read once first: an address that is not a feed is refused |
| `feeds_unfollow {address}` | unfollow a feed (a deed) | |

The feeds followed are its own file in its data folder (`feeds.tsv`); its card in her Settings may name some too
(`feeds`: addresses, comma separated). It names itself in its User-Agent and reads a feed again only after ten
minutes. RSS 2.0, RSS 1.0 and Atom, read by a small reader of its own (a module may not use `encoding/xml`).

## Build and test

    CGO_ENABLED=0 go test ./...      # the module in Nina's own module host, on invented feeds
    tinygo build -target=wasip1 -buildmode=c-shared -no-debug -opt=z -o nina-feeds.wasm ./cmd/nina-feeds

GPL-3.0 (LICENSE).
