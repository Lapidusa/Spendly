package usecase

import (
	"context"
	"encoding/csv"
	"io"
	"sync"
)

// The reader also owns ordered delivery. At most 2*workers records can
// exist between Read and apply, even when the first worker is slow.
func orderedRows(parent context.Context, r *csv.Reader, workers int, prepare func([]string) prepared, apply func(int, prepared) error) error {
	type job struct {
		index, line int
		fields      []string
	}
	type result struct {
		index, line int
		value       prepared
	}
	ctx, cancel := context.WithCancel(parent)
	window := 2 * workers
	jobs := make(chan job, window)
	results := make(chan result, window)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case j, ok := <-jobs:
					if !ok || ctx.Err() != nil {
						return
					}
					item := result{j.index, j.line, prepare(j.fields)}
					select {
					case results <- item:
					case <-ctx.Done():
						return
					}
				}
			}
		})
	}
	defer func() { cancel(); close(jobs); wg.Wait(); close(results) }()
	pending := make(map[int]result, window)
	sent, next := 0, 0
	eof := false
	for {
		for !eof && sent-next < window {
			if err := ctx.Err(); err != nil {
				return err
			}
			fields, err := r.Read()
			if err == io.EOF {
				eof = true
				break
			}
			if err != nil {
				return ErrCSVFormat
			}
			line, _ := r.FieldPos(0)
			// Capacity is the entire window. There is always room before sent++.
			jobs <- job{sent, line, fields}
			sent++
		}
		if sent == next {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case item := <-results:
			pending[item.index] = item
		}
		for {
			item, ok := pending[next]
			if !ok {
				break
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := apply(item.line, item.value); err != nil {
				return err
			}
			delete(pending, next)
			next++
		}
	}
}
