package angel

import (
	"context"
	"sync"
)

// Fake is an in-memory QuoteClient for tests: returns Data[exchange+":"+token] for each requested token.
type Fake struct {
	mu    sync.Mutex
	Data  map[string]Quote
	Err   error
	Calls int
}

func (f *Fake) Quotes(_ context.Context, tokens map[string][]string) ([]Quote, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	if f.Err != nil {
		return nil, f.Err
	}
	var out []Quote
	for ex, toks := range tokens {
		for _, t := range toks {
			if q, ok := f.Data[ex+":"+t]; ok {
				q.Exchange, q.Token = ex, t
				out = append(out, q)
			}
		}
	}
	return out, nil
}
