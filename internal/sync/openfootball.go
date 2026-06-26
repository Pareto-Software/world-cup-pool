package sync

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/oyvhov/world-cup-pool/internal/seed"
	"github.com/oyvhov/world-cup-pool/internal/topscorer"
)

// openfootball is the free live-results source: the same project we seed
// from publishes scores into 2026/worldcup.json during the tournament.
// Matches map 1:1 to our rows by the shared deterministic ExtID (no team
// name aliasing), and its `score.et` is already the cumulative after-120
// score — exactly our model.
const ofLiveURL = "https://raw.githubusercontent.com/upbound-web/worldcup-live.json/master/2026/worldcup.json"

type ofScore struct {
	FT []int `json:"ft"`
	ET []int `json:"et"`
	P  []int `json:"p"`
}
type ofGoal struct {
	Name    string `json:"name"`
	Minute  int    `json:"minute"`
	Penalty bool   `json:"penalty"`
	OwnGoal bool   `json:"owngoal"`
}
type ofLiveMatch struct {
	Round  string   `json:"round"`
	Num    int      `json:"num"`
	Team1  string   `json:"team1"`
	Team2  string   `json:"team2"`
	Group  string   `json:"group"`
	Score  *ofScore `json:"score"`
	Goals1 []ofGoal `json:"goals1"`
	Goals2 []ofGoal `json:"goals2"`
}

// aggregateScorers tallies Golden Boot goals from openfootball's per-match goal
// feed. Entries in goals1 are credited to team1, goals2 to team2. Own goals are
// skipped — they don't count toward the scorer and openfootball files them under
// the team that benefited, so the team attribution would be wrong too. Penalties
// count (they count toward the real Golden Boot). The result is sorted by goals
// descending, then name, with sequential ranks from 1. openfootball carries no
// assists, so the real assists/minutes tiebreaker isn't available — top ties
// resolve alphabetically.
func aggregateScorers(matches []ofLiveMatch) []topscorer.OpenfootballScorer {
	type key struct{ name, team string }
	totals := map[key]int{}
	order := []key{}
	add := func(team string, goals []ofGoal) {
		for _, goal := range goals {
			if goal.OwnGoal {
				continue
			}
			name := strings.TrimSpace(goal.Name)
			if name == "" {
				continue
			}
			k := key{name: name, team: team}
			if _, seen := totals[k]; !seen {
				order = append(order, k)
			}
			totals[k]++
		}
	}
	for _, match := range matches {
		add(match.Team1, match.Goals1)
		add(match.Team2, match.Goals2)
	}

	scorers := make([]topscorer.OpenfootballScorer, 0, len(order))
	for _, k := range order {
		scorers = append(scorers, topscorer.OpenfootballScorer{
			Name:     k.name,
			TeamName: k.team,
			Goals:    totals[k],
		})
	}
	sort.SliceStable(scorers, func(first, second int) bool {
		if scorers[first].Goals != scorers[second].Goals {
			return scorers[first].Goals > scorers[second].Goals
		}
		return scorers[first].Name < scorers[second].Name
	})
	for index := range scorers {
		scorers[index].Rank = index + 1
	}
	return scorers
}

func pi(v int) *int { return &v }

// openfootballSync pulls openfootball's live JSON and applies any results.
// Idempotent: a record is only saved when something actually changed.
func openfootballSync(ctx context.Context, app core.App) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ofLiveURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "wm-tips/1.0")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("openfootball fetch: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("openfootball: status %d", resp.StatusCode)
	}
	var doc struct {
		Matches []ofLiveMatch `json:"matches"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return err
	}

	byExt := map[string]*core.Record{}
	recs, err := app.FindRecordsByFilter("matches", "id != ''", "", 0, 0)
	if err != nil {
		return err
	}
	for _, r := range recs {
		byExt[r.GetString("extId")] = r
	}

	updated := 0
	for _, m := range doc.Matches {
		if m.Score == nil || len(m.Score.FT) != 2 {
			continue // not played yet
		}
		rec := byExt[seed.ExtID(m.Round, m.Num, m.Group, m.Team1, m.Team2)]
		if rec == nil {
			continue
		}
		ftH, ftA := m.Score.FT[0], m.Score.FT[1]
		var etH, etA, penH, penA *int
		if len(m.Score.ET) == 2 { // cumulative after-120
			etH, etA = pi(m.Score.ET[0]), pi(m.Score.ET[1])
		}
		if len(m.Score.P) == 2 {
			penH, penA = pi(m.Score.P[0]), pi(m.Score.P[1])
		}
		// Skip if nothing changed (avoids needless recompute storms).
		if rec.GetString("status") == "finished" &&
			rec.GetInt("ftHome") == ftH && rec.GetInt("ftAway") == ftA &&
			rec.GetInt("penHome") == ip(penH) && rec.GetInt("penAway") == ip(penA) &&
			rec.GetInt("etHome") == ip(etH) && rec.GetInt("etAway") == ip(etA) {
			continue
		}
		applyResult(rec, "finished", pi(ftH), pi(ftA), etH, etA, penH, penA)
		if app.Save(rec) == nil {
			updated++
		}
	}
	// Golden Boot: openfootball is our only scorer source. Derive the tally
	// from the same feed and upsert it. Log-and-continue — a scorer hiccup must
	// never fail the results sync.
	if err := topscorer.ApplyOpenfootballScorers(app, aggregateScorers(doc.Matches)); err != nil {
		log.Printf("[sync] openfootball golden boot: %v", err)
	}

	if err := ResolveBracket(app); err != nil {
		return err
	}
	return nil
}
