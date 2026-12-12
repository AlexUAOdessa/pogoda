// Тесты пакета report на подставном источнике данных без обращения к сети.
package report

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"pogoda/internal/config"
	"pogoda/internal/weather"
)

// fixture — подставной источник: возвращает заранее заданные ряды a (основной) и b (MET).
type fixture struct{ a, b weather.Series }

// Resolve возвращает ошибку для города «Ошибочный», остальные «находит» в Польше.
func (f fixture) Resolve(_ context.Context, query string) (weather.City, error) {
	if query == "Ошибочный" {
		return weather.City{}, errors.New("город не найден")
	}
	return weather.City{Name: query, Code: "PL", Zone: "Europe/Warsaw"}, nil
}

// Forecast возвращает основной ряд.
func (f fixture) Forecast(context.Context, weather.City) (weather.Series, error) { return f.a, nil }

// CompareSource возвращает ряд для сверки.
func (f fixture) CompareSource(context.Context, weather.City) (weather.Series, error) {
	return f.b, nil
}

// HasSecondary: сверка включена.
func (f fixture) HasSecondary() bool { return true }

// Расхождение выводится только для общего времени. Остальные точки используют доступный источник.
func TestReport(t *testing.T) {
	now := time.Date(2026, 12, 10, 10, 20, 0, 0, time.UTC)
	first := now.Truncate(time.Hour).Add(time.Hour)
	a := weather.Series{first.Unix(): {Temperature: 4, Wind: 12}}
	b := weather.Series{first.Unix(): {Temperature: 10, Wind: 13}, first.Add(6 * time.Hour).Unix(): {Temperature: 7, Wind: 20}}
	c := config.Config{Cities: config.Cities{"Ошибочный", "Варшава"}, Location: time.UTC,
		Weather: config.Weather{TempTolerance: 3, WindTolerance: 15}}
	// Строим сводку по двум городам, один из которых не находится.
	s, count := Build(context.Background(), c, fixture{a, b}, now)
	if count != 1 {
		t.Fatalf("число городов: %d", count)
	}
	for _, want := range []string{"город не найден", "10.12 12:00 CET", "РАСХОЖДЕНИЕ", "резерв: MET Norway, без сверки"} {
		if !strings.Contains(s, want) {
			t.Errorf("нет %q в отчёте\n%s", want, s)
		}
	}
}
