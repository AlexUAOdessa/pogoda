// Пакет report формирует одинаковую текстовую сводку для терминала и почты:
// для каждого города берёт прогноз основного источника, сверяет его с
// резервным и выводит четыре точки — ближайший час, +6, +12 и +24 часа.
package report

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"pogoda/internal/config"
	"pogoda/internal/weather"
)

// Source — источник погодных данных. Интерфейс позволяет подменить сеть в тестах.
type Source interface {
	Resolve(context.Context, string) (weather.City, error)
	Forecast(context.Context, weather.City) (weather.Series, error)
	CompareSource(context.Context, weather.City) (weather.Series, error)
	HasSecondary() bool
}

// Build возвращает текст сводки и число городов, для которых получен хотя бы один прогноз.
func Build(ctx context.Context, c config.Config, source Source, now time.Time) (string, int) {
	var b strings.Builder
	fmt.Fprintf(&b, "Погода • %s [%s]\n", now.In(c.Location).Format("02.01.2006 15:04"), c.Location)
	success := 0 // города, по которым есть данные
	usedMET := false
	// Первая точка — ближайший целый час UTC, не раньше текущего момента.
	first := now.UTC().Truncate(time.Hour)
	if now.After(first) {
		first = first.Add(time.Hour)
	}
	for _, query := range c.Cities {
		if ctx.Err() != nil {
			break
		}
		// Находим координаты и часовой пояс города через геокодер.
		city, err := source.Resolve(ctx, query)
		if err != nil {
			fmt.Fprintf(&b, "\n%s — %v\n", query, err)
			continue
		}
		// Время в сводке показываем в часовом поясе города.
		zone, e := time.LoadLocation(city.Zone)
		if e != nil {
			zone = time.UTC
		}
		fmt.Fprintf(&b, "\n%s (%s, %s)\n", city.Name, city.Code, zone)
		// Основной прогноз (Open-Meteo) и, если включена сверка, второй (MET Norway).
		a, errA := source.Forecast(ctx, city)
		var bSeries weather.Series
		var errB error
		if source.HasSecondary() {
			bSeries, errB = source.CompareSource(ctx, city)
		}
		if errA != nil {
			fmt.Fprintf(&b, "  %s недоступен: %v\n", weather.Primary, errA)
		}
		if errB != nil {
			fmt.Fprintf(&b, "  %s недоступен: %v\n", weather.Secondary, errB)
		}
		if !source.HasSecondary() {
			fmt.Fprintln(&b, "  Сверка отключена: укажите контакт MET Norway.")
		}
		found := false
		for _, hours := range []int{0, 6, 12, 24} {
			t := first.Add(time.Duration(hours) * time.Hour)
			main, okA := a[t.Unix()]
			alt, okB := bSeries[t.Unix()]
			stamp := t.In(zone).Format("02.01 15:04 MST")
			if !okA && !okB {
				fmt.Fprintf(&b, "  %s · прогноз отсутствует\n", stamp)
				continue
			}
			found = true
			if okB {
				usedMET = true
			}
			// Есть оба источника — показываем сверку; иначе — тот, что доступен.
			switch {
			case okA && okB:
				fmt.Fprintf(&b, "  %s · %s · %s\n", stamp, point(main), compare(main, alt, c.Weather))
			case okA:
				fmt.Fprintf(&b, "  %s · %s · %s, без сверки\n", stamp, point(main), weather.Primary)
			default:
				fmt.Fprintf(&b, "  %s · %s · резерв: %s, без сверки\n", stamp, point(alt), weather.Secondary)
			}
		}
		if found {
			success++
		}
	}
	// Указание источников данных (требование их условий использования).
	fmt.Fprintln(&b, "\nГеокодирование: Open-Meteo / GeoNames (https://open-meteo.com/en/docs/geocoding-api).")
	fmt.Fprintln(&b, "Прогноз: NOAA через Open-Meteo (https://open-meteo.com/en/docs/gfs-api).")
	if usedMET {
		fmt.Fprintln(&b, "Сверка и резерв: MET Norway (https://api.met.no/). CC BY 4.0: https://creativecommons.org/licenses/by/4.0/. Ветер переведён в км/ч.")
	}
	return b.String(), success
}

// point форматирует одну точку прогноза: температура, ветер и описание погоды.
func point(p weather.Point) string {
	return fmt.Sprintf("%+.1f °C, ветер %.1f км/ч, %s", p.Temperature, p.Wind, weather.Condition(p))
}

// compare выводит значения MET Norway и разницу с основным прогнозом,
// отмечая «РАСХОЖДЕНИЕ», если превышен порог по температуре или ветру.
func compare(a, b weather.Point, c config.Weather) string {
	t, w := math.Abs(a.Temperature-b.Temperature), math.Abs(a.Wind-b.Wind)
	status := "в пределах порогов"
	if t > c.TempTolerance || w > c.WindTolerance {
		status = "РАСХОЖДЕНИЕ"
	}
	return fmt.Sprintf("MET: %+.1f °C, %.1f км/ч (Δ %.1f °C, %.1f км/ч; %s)", b.Temperature, b.Wind, t, w, status)
}
