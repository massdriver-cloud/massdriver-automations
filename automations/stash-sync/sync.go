package stashsync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
)

// maxParallelQueries limits the queries that run at once in a cycle.
const maxParallelQueries = 8

// A health dot whose alarm is missing shows that its health is unknown. Keeping the last state would read healthy.
const (
	healthKey     = "md/v1/health"
	healthField   = "state"
	unknownHealth = "unknown"
	unknownColor  = "gray"
)

// queryTimeout bounds one query, so a slow source does not hold up a cycle.
const queryTimeout = 30 * time.Second

// readings runs every rule's query and returns each group's entry. A group whose queries all fail, or whose
// single query fails, has no entry. A JSON group leaves out the fields whose queries fail. A health state from text
// rules is unknown, not left out, when its alarm is missing.
func readings(ctx context.Context, groups []*group, sources map[string]Source) []Entry {
	log := automation.Logger(ctx)

	type result struct {
		value any
		color string
		err   error
	}
	results := make([][]result, len(groups))
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxParallelQueries)
	for gi, g := range groups {
		results[gi] = make([]result, len(g.rules))
		for ri, r := range g.rules {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				v, color, err := evaluate(ctx, r, sources)
				results[gi][ri] = result{v, color, err}
			}()
		}
	}
	wg.Wait()

	entries := make([]Entry, 0, len(groups))
	for gi, g := range groups {
		attrs := []any{"scope", g.scope.Kind, "scope_id", g.scope.ID, "key", g.key}
		e := Entry{Scope: g.scope, Key: g.key, Format: g.format, Label: g.label}
		if g.whole {
			res := results[gi][0]
			if res.err != nil {
				logQueryError(log, g.rules[0], res.err, attrs...)
				continue
			}
			e.Data = res.value
			entries = append(entries, e)
			continue
		}
		fields := map[string]any{}
		for ri, r := range g.rules {
			res := results[gi][ri]
			if res.err != nil {
				logQueryError(log, r, res.err, append(attrs, "field", r.metric.Field)...)
				continue
			}
			fields[r.metric.Field] = res.value
			if res.color != "" {
				fields[colorField] = res.color
			}
		}
		if len(fields) == 0 {
			continue
		}
		e.Data = fields
		entries = append(entries, e)
	}
	return entries
}

// logQueryError logs a query with no data at debug, because a quiet metric is normal, a missing alarm at warn, so a
// deleted or misnamed alarm shows, and other errors at error.
func logQueryError(log *slog.Logger, r rule, err error, attrs ...any) {
	switch {
	case errors.Is(err, ErrNoData):
		log.Debug("query has no data", attrs...)
	case errors.Is(err, ErrAlarmNotFound):
		alarm := ""
		if q, ok := r.query.(*CloudWatchQuery); ok {
			alarm = q.Alarm
		}
		log.Warn("alarm not found", append(attrs, "alarm", alarm)...)
	default:
		log.Error("query failed", append(attrs, "err", err)...)
	}
}

// evaluate returns a rule's value, its fixed value or its query's number after scale, default, and text, and the
// color of the text rule that applied. A health state from text rules whose alarm is missing is unknown and gray.
func evaluate(ctx context.Context, r rule, sources map[string]Source) (any, string, error) {
	m := r.metric
	if r.query == nil {
		v, err := fixedValue(m.Field != "", r.value)
		return v, "", err
	}
	src, ok := sources[r.query.source()]
	if !ok {
		return nil, "", fmt.Errorf("%s is not set up", r.query.source())
	}
	qctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	v, err := src.Query(qctx, r.query)
	if errors.Is(err, ErrNoData) && m.Default != nil {
		v, err = *m.Default, nil
	}
	if errors.Is(err, ErrAlarmNotFound) && m.Key == healthKey && m.Field == healthField && len(m.Text) > 0 {
		alarm := ""
		if q, ok := r.query.(*CloudWatchQuery); ok {
			alarm = q.Alarm
		}
		slog.WarnContext(ctx, "alarm not found; health is unknown", "alarm", alarm)
		return unknownHealth, unknownColor, nil
	}
	if err != nil {
		return nil, "", err
	}
	if m.Scale != nil {
		v *= *m.Scale
	}
	if m.Field != "" && len(m.Text) == 0 {
		return round(v), "", nil
	}
	s, color := text(m.Text, v)
	return s, color, nil
}

// fixedValue is a metric's `value`, for a field or a whole entry. A TEXT entry takes a scalar as text.
func fixedValue(field bool, value any) (any, error) {
	if field {
		return normalize(value), nil
	}
	switch v := value.(type) {
	case map[string]any:
		return normalize(v), nil
	case string:
		return v, nil
	case int:
		return strconv.Itoa(v), nil
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), nil
	case bool:
		return strconv.FormatBool(v), nil
	}
	return nil, errors.New("a fixed TEXT value must be a string or a number")
}

// text is the text and color of the first rule that applies to v, or v itself with no color.
func text(rules []TextRule, v float64) (string, string) {
	for _, t := range rules {
		if t.Below == nil || v < *t.Below {
			return t.Text, t.Color
		}
	}
	return strconv.FormatFloat(round(v), 'f', -1, 64), ""
}

// round keeps two decimal places, so noise below that does not count as a change.
func round(v float64) float64 { return math.Round(v*100) / 100 }
