package core

// Link history: the links people posted in one channel or private chat, newest first, read
// from its history log (logs/<network>/<buffer>.jsonl). Nothing extra is stored.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"sort"
	"strings"
)

type LinkItem struct {
	URL   string `json:"url"`
	Nick  string `json:"nick"`
	Time  int64  `json:"time"`
	Text  string `json:"text"`  // the message it was in, without formatting
	Self  bool   `json:"self"`  // you posted it
	Count int    `json:"count"` // how many times it was posted (this is the latest)
}

type LinkResult struct {
	Links   []LinkItem `json:"links"`
	More    bool       `json:"more"`    // there were more than shown
	Logging bool       `json:"logging"` // history is being kept (off = nothing to read)
}

const linkHistoryMax = 500

// LinkHistory lists the links posted in buffer on server, newest first, each link once.
func (a *App) LinkHistory(server, buffer string) LinkResult {
	res := LinkResult{Links: []LinkItem{}, Logging: a.store.Get().Settings.Logging}
	name := ""
	for _, sv := range a.store.Get().Servers {
		if sv.ID == server {
			name = sv.Name
		}
	}
	if name == "" || buffer == "" || strings.HasPrefix(buffer, "*") {
		return res
	}
	a.logMu.Lock()
	data, err := os.ReadFile(a.logPath(name, buffer))
	a.logMu.Unlock()
	if err != nil {
		return res
	}
	byURL := map[string]*LinkItem{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte("://")) && !bytes.Contains(line, []byte("www.")) {
			continue
		}
		var ev Event
		if json.Unmarshal(line, &ev) != nil || ev.Type != "msg" {
			continue
		}
		text := stripFormatting(ev.Text)
		if !ev.Self {
			text = a.maskFiltered(text)
		}
		for _, u := range urlRe.FindAllString(text, 20) {
			u = strings.TrimRight(u, ".,;:!?'\")]}>")
			if strings.HasPrefix(strings.ToLower(u), "www.") {
				u = "https://" + u
			}
			if len(u) < 10 || len(u) > 2000 {
				continue
			}
			if it := byURL[u]; it != nil {
				it.Count++
				if ev.Time >= it.Time {
					it.Nick, it.Time, it.Text, it.Self = ev.Nick, ev.Time, text, ev.Self
				}
				continue
			}
			byURL[u] = &LinkItem{URL: u, Nick: ev.Nick, Time: ev.Time, Text: text, Self: ev.Self, Count: 1}
		}
	}
	for _, it := range byURL {
		if len(it.Text) > 400 {
			it.Text = it.Text[:400] + "…"
		}
		res.Links = append(res.Links, *it)
	}
	sort.Slice(res.Links, func(i, j int) bool {
		if res.Links[i].Time != res.Links[j].Time {
			return res.Links[i].Time > res.Links[j].Time
		}
		return res.Links[i].URL < res.Links[j].URL
	})
	if len(res.Links) > linkHistoryMax {
		res.Links, res.More = res.Links[:linkHistoryMax], true
	}
	return res
}
