// Пакет weather получает почасовые прогнозы и сопоставляет их по времени UTC.
// Основной источник — Open-Meteo (модель NOAA GFS), второй — MET Norway;
// поиск городов выполняет геокодер Open-Meteo.
package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Названия источников для текста сводки.
const Primary = "Open-Meteo (NOAA GFS)"
const Secondary = "MET Norway"

// City — найденный геокодером город: название, страна, часовой пояс и координаты.
type City struct {
	Name    string
	Country string
	Code    string  `json:"country_code"`
	Zone    string  `json:"timezone"`
	Lat     float64 `json:"latitude"`
	Lon     float64 `json:"longitude"`
}

// Point — прогноз на один час. Code — код погоды Open-Meteo, Symbol — символ MET Norway.
type Point struct {
	Temperature float64
	Wind        float64
	Code        *int
	Symbol      string
}

// Series — почасовой прогноз: ключ — время в секундах Unix (UTC).
type Series map[int64]Point

// cacheEntry — сохранённый ответ MET Norway со сроком годности и меткой Last-Modified.
type cacheEntry struct {
	body     []byte
	expires  time.Time
	modified string
}

// Client используется одним циклом рассылки. Кэш живёт до завершения процесса.
type Client struct {
	http                        *http.Client
	contact                     string
	cache                       map[string]cacheEntry
	cities                      map[string]City
	geoURL, forecastURL, metURL string
}

// New создаёт клиент с тайм-аутом HTTP-запросов и контактом для MET Norway
// (пустой контакт отключает сверку).
func New(timeout time.Duration, contact string) *Client {
	return &Client{
		http: &http.Client{Timeout: timeout}, contact: contact,
		cache: make(map[string]cacheEntry), cities: make(map[string]City),
		geoURL:      "https://geocoding-api.open-meteo.com/v1/search",
		forecastURL: "https://api.open-meteo.com/v1/gfs",
		metURL:      "https://api.met.no/weatherapi/locationforecast/2.0/compact",
	}
}

// get выполняет GET-запрос и разбирает JSON-ответ в out. Для MET Norway (met=true)
// добавляет контакт в User-Agent, кэширует ответ до Expires и использует If-Modified-Since.
func (c *Client) get(ctx context.Context, endpoint string, q url.Values, met bool, out any) error {
	target := endpoint + "?" + q.Encode()
	cached := c.cache[target]
	if time.Now().Before(cached.expires) {
		return json.Unmarshal(cached.body, out)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	agent := "Pogoda/1.0"
	if met {
		agent += " " + c.contact
		if cached.modified != "" {
			req.Header.Set("If-Modified-Since", cached.modified)
		}
	}
	req.Header.Set("User-Agent", agent)
	// Отправляем запрос.
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	expires, _ := http.ParseTime(resp.Header.Get("Expires"))
	// 304 Not Modified — данные не изменились, используем кэш и продлеваем срок.
	if resp.StatusCode == http.StatusNotModified && len(cached.body) > 0 {
		cached.expires = expires
		c.cache[target] = cached
		return json.Unmarshal(cached.body, out)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNonAuthoritativeInfo {
		return fmt.Errorf("%s: HTTP %d", req.URL.Host, resp.StatusCode)
	}
	const limit = 4 << 20
	// Читаем не больше 4 МиБ, чтобы не переполнить память при некорректном ответе.
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if len(body) > limit {
		return errors.New("слишком большой ответ погодного API")
	}
	if err := json.Unmarshal(body, out); err != nil {
		return err
	}
	if met {
		c.cache[target] = cacheEntry{body: body, expires: expires, modified: resp.Header.Get("Last-Modified")}
	}
	return nil
}

// Resolve находит город по строке «город» или «страна/город». Страна задаётся
// кодом ISO из двух букв или названием. Результат кэшируется на время работы процесса.
func (c *Client) Resolve(ctx context.Context, query string) (City, error) {
	if city, ok := c.cities[query]; ok {
		return city, nil
	}
	country, name, qualified := strings.Cut(query, "/")
	if !qualified {
		name, country = country, ""
	}
	q := url.Values{"name": {name}, "language": {"ru"}, "count": {"20"}}
	if country != "" {
		if len(country) == 2 && strings.Trim(strings.ToUpper(country), "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
			q.Set("countryCode", strings.ToUpper(country))
		} else {
			// Геокодер принимает название страны после запятой в поисковом запросе.
			q.Set("name", name+", "+country)
		}
	}
	var reply struct{ Results []City }
	// Запрос к геокодеру.
	if err := c.get(ctx, c.geoURL, q, false, &reply); err != nil {
		return City{}, err
	}
	for _, city := range reply.Results {
		if city.Name == "" || city.Code == "" || math.Abs(city.Lat) > 90 || math.Abs(city.Lon) > 180 {
			continue
		}
		if q.Get("countryCode") != "" && !strings.EqualFold(q.Get("countryCode"), city.Code) {
			continue
		}
		c.cities[query] = city
		return city, nil
	}
	return City{}, fmt.Errorf("город %q не найден. Уточните написание или задайте код страны", query)
}

// coords усекает координаты до четырёх знаков (требование MET Norway, заодно улучшает кэширование).
func coords(city City) (string, string) {
	return fmt.Sprintf("%.4f", math.Trunc(city.Lat*1e4)/1e4), fmt.Sprintf("%.4f", math.Trunc(city.Lon*1e4)/1e4)
}

// Forecast возвращает почасовой прогноз Open-Meteo (NOAA GFS) на 3 дня для города.
func (c *Client) Forecast(ctx context.Context, city City) (Series, error) {
	lat, lon := coords(city)
	q := url.Values{"latitude": {lat}, "longitude": {lon}, "timeformat": {"unixtime"},
		"timezone": {"GMT"}, "forecast_days": {"3"}, "wind_speed_unit": {"kmh"},
		"hourly": {"temperature_2m,wind_speed_10m,weather_code"}}
	var reply struct {
		Hourly struct {
			Time []int64
			Temp []*float64 `json:"temperature_2m"`
			Wind []*float64 `json:"wind_speed_10m"`
			Code []*int     `json:"weather_code"`
		}
	}
	// Запрос прогноза Open-Meteo.
	if err := c.get(ctx, c.forecastURL, q, false, &reply); err != nil {
		return nil, err
	}
	h := reply.Hourly
	if len(h.Time) != len(h.Temp) || len(h.Time) != len(h.Wind) {
		return nil, errors.New("неполные почасовые данные")
	}
	series := make(Series)
	for i, t := range h.Time {
		if h.Temp[i] == nil || h.Wind[i] == nil || !valid(*h.Temp[i], *h.Wind[i]) {
			continue
		}
		p := Point{Temperature: *h.Temp[i], Wind: *h.Wind[i]}
		if i < len(h.Code) {
			p.Code = h.Code[i]
		}
		series[t] = p
	}
	if len(series) == 0 {
		return nil, errors.New("нет корректных данных")
	}
	return series, nil
}

// HasSecondary сообщает, включена ли сверка с MET Norway (задан ли контакт).
func (c *Client) HasSecondary() bool { return c.contact != "" }

// CompareSource возвращает прогноз MET Norway для сверки; скорость ветра переводится из м/с в км/ч.
func (c *Client) CompareSource(ctx context.Context, city City) (Series, error) {
	if !c.HasSecondary() {
		return nil, errors.New("контакт MET Norway не задан")
	}
	lat, lon := coords(city)
	var reply struct {
		Properties struct {
			Timeseries []struct {
				Time time.Time
				Data struct {
					Instant struct {
						Details struct {
							Temp *float64 `json:"air_temperature"`
							Wind *float64 `json:"wind_speed"`
						}
					}
					Next struct {
						Summary struct {
							Symbol string `json:"symbol_code"`
						}
					} `json:"next_1_hours"`
				}
			}
		}
	}
	// Запрос прогноза MET Norway (с кэшем).
	if err := c.get(ctx, c.metURL, url.Values{"lat": {lat}, "lon": {lon}}, true, &reply); err != nil {
		return nil, err
	}
	series := make(Series)
	for _, item := range reply.Properties.Timeseries {
		d := item.Data.Instant.Details
		if d.Temp == nil || d.Wind == nil || !valid(*d.Temp, *d.Wind*3.6) || item.Time.IsZero() {
			continue
		}
		series[item.Time.Unix()] = Point{Temperature: *d.Temp, Wind: *d.Wind * 3.6, Symbol: item.Data.Next.Summary.Symbol}
	}
	if len(series) == 0 {
		return nil, errors.New("нет корректных данных")
	}
	return series, nil
}

// valid отбрасывает физически невозможные значения температуры (°C) и ветра (км/ч).
func valid(temp, wind float64) bool {
	return temp >= -100 && temp <= 70 && wind >= 0 && wind <= 500
}

// Condition возвращает описание погоды на русском: по коду Open-Meteo (WMO),
// а если кода нет — по символу MET Norway.
func Condition(p Point) string {
	if p.Code == nil {
		s := p.Symbol
		switch {
		case strings.Contains(s, "thunder"):
			return "гроза"
		case strings.Contains(s, "sleet"):
			return "мокрый снег"
		case strings.Contains(s, "snow"):
			return "снег"
		case strings.Contains(s, "rain"):
			return "дождь"
		case strings.HasPrefix(s, "clearsky"):
			return "ясно"
		case strings.HasPrefix(s, "fair"), strings.HasPrefix(s, "partlycloudy"):
			return "переменная облачность"
		case s == "cloudy":
			return "облачно"
		case s == "fog":
			return "туман"
		default:
			return "условия не указаны"
		}
	}
	switch code := *p.Code; {
	case code == 0:
		return "ясно"
	case code == 1 || code == 2:
		return "переменная облачность"
	case code == 3:
		return "облачно"
	case code == 45 || code == 48:
		return "туман"
	case code >= 51 && code <= 57:
		return "морось"
	case code >= 61 && code <= 67:
		return "дождь"
	case code >= 71 && code <= 77:
		return "снег"
	case code >= 80 && code <= 82:
		return "ливень"
	case code == 85 || code == 86:
		return "снегопад"
	case code >= 95 && code <= 99:
		return "гроза"
	default:
		return "условия не указаны"
	}
}
