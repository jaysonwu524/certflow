package observability

import (
	"context"
	"log/slog"
	"time"

	"github.com/regenbio/certflow/apps/control-plane/internal/id"
	"github.com/regenbio/certflow/apps/control-plane/internal/store"
)

func (m *Metrics) Monitor(ctx context.Context, s *store.Store, logger *slog.Logger) {
	instance := id.New()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		sample, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := m.sample(sample, s, instance)
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Error("sample automation health", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Metrics) sample(ctx context.Context, s *store.Store, instance string) error {
	if err := s.MonitorTick(ctx, instance, time.Since(m.started) >= 5*time.Minute); err != nil {
		return err
	}
	stats, err := s.Monitoring(ctx, "", "")
	if err != nil {
		return err
	}
	m.oldest.Set(stats.Oldest)
	for _, stage := range stats.Stages {
		value := float64(0)
		if stage.Success != nil {
			value = float64(stage.Success.Unix())
		}
		m.scans.WithLabelValues(stage.Stage).Set(value)
	}
	counts, err := s.OpenIncidentCounts(ctx)
	if err != nil {
		return err
	}
	m.alerts.Reset()
	for _, count := range counts {
		m.alerts.WithLabelValues(count.Kind, count.Severity).Set(float64(count.Count))
	}
	m.heartbeat.SetToCurrentTime()
	return nil
}
