package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"ledger/internal/domain"
)

// reportTTL задаёт срок хранения завершённого отчёта в Redis.
const reportTTL = 30 * time.Second

// GetReportSummary включает обе даты в диапазон и кеширует результат на 30 секунд.
// Для CLI и Redis сохраняется массив записей с category и amount.
func (s *Service) GetReportSummary(ctx context.Context, from, to string) ([]domain.CategoryTotal, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	start, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return nil, fmt.Errorf("from: ожидается дата YYYY-MM-DD: %w", err)
	}
	end, err := time.Parse(time.DateOnly, to)
	if err != nil {
		return nil, fmt.Errorf("to: ожидается дата YYYY-MM-DD: %w", err)
	}
	if start.After(end) {
		return nil, errors.New("from должна быть не позже to")
	}

	key := "report:summary:" + from + ":" + to
	if s.cache != nil {
		cached, hit, err := s.cache.Get(ctx, key)
		if cause := ctx.Err(); cause != nil {
			return nil, cause
		}
		switch {
		case err != nil:
			log.Printf("cache read failed %s: %v", key, err)
		case hit:
			log.Printf("cache hit %s", key)
			return cached, nil
		default:
			log.Printf("cache miss %s", key)
		}
	}

	rows, err := s.calculateReport(ctx, from, to, log.Printf)
	if cause := ctx.Err(); cause != nil {
		return nil, cause
	}
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		if err := s.cache.Set(ctx, key, rows, reportTTL); err != nil {
			log.Printf("cache write failed %s: %v", key, err)
		}
	}
	if cause := ctx.Err(); cause != nil {
		return nil, cause
	}
	return rows, nil
}

// GetReportTotals адаптирует отчёт для HTTP, сохраняя формат кеша и CLI.
func (s *Service) GetReportTotals(ctx context.Context, from, to string) (map[string]int, error) {
	rows, err := s.GetReportSummary(ctx, from, to)
	if err != nil {
		return nil, err
	}
	totals := make(map[string]int, len(rows))
	for _, row := range rows {
		totals[row.Category] = row.Amount
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return totals, nil
}

// calculateReport запускает запросы по категориям и ждёт работников и heartbeat перед возвратом.
func (s *Service) calculateReport(ctx context.Context, from, to string, logf func(string, ...any)) ([]domain.CategoryTotal, error) {
	workCtx, cancel := context.WithCancel(ctx)
	heartbeatDone := make(chan struct{})
	go reportHeartbeat(workCtx, heartbeatDone, logf)
	defer func() {
		cancel()
		<-heartbeatDone
	}()

	categories, err := s.reports.Categories(workCtx, from, to)
	if cause := ctx.Err(); cause != nil {
		return nil, cause
	}
	if err != nil {
		return nil, err
	}

	rows := make([]domain.CategoryTotal, len(categories))
	var workers sync.WaitGroup
	var firstError error
	var once sync.Once
	for i, category := range categories {
		if workCtx.Err() != nil {
			break
		}
		workers.Add(1)
		go func(i int, category string) {
			defer workers.Done()
			select {
			case s.reportSlots <- struct{}{}:
				defer func() { <-s.reportSlots }()
			case <-workCtx.Done():
				return
			}
			if workCtx.Err() != nil {
				return
			}
			amount, err := s.reports.CategoryTotal(workCtx, from, to, category)
			if err != nil {
				// Сохраняем исходную ошибку до отмены соседних запросов.
				once.Do(func() {
					firstError = fmt.Errorf("категория %q: %w", category, err)
					cancel()
				})
				return
			}
			rows[i] = domain.CategoryTotal{Category: category, Amount: amount}
		}(i, category)
	}
	workers.Wait()
	logf("report workers stopped")
	if cause := ctx.Err(); cause != nil {
		return nil, cause
	}
	if firstError != nil {
		return nil, firstError
	}
	return rows, nil
}

// reportHeartbeat пишет сигнал активности раз в 400 мс и закрывает done после остановки тикера.
func reportHeartbeat(ctx context.Context, done chan<- struct{}, logf func(string, ...any)) {
	ticker := time.NewTicker(400 * time.Millisecond)
	defer func() {
		ticker.Stop()
		logf("report heartbeat stopped")
		close(done)
	}()
	for {
		select {
		case <-ticker.C:
			logf("report calculation in progress")
		case <-ctx.Done():
			return
		}
	}
}
