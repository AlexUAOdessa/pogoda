// Тесты пакета weather на локальном HTTP-сервере вместо реальных API.
package weather

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// Проверяем час UTC, перевод скорости ветра и повторное использование ответа MET.
func TestProviders(t *testing.T) {
	var calls atomic.Int32
	handler := http.NewServeMux()
	handler.HandleFunc("/geo", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("countryCode") != "PL" {
			t.Error("потерян фильтр страны")
		}
		fmt.Fprint(w, `{"results":[{"name":"Варшава","country_code":"PL","latitude":52.23456,"longitude":21.01}]}`)
	})
	handler.HandleFunc("/gfs", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("latitude") != "52.2345" {
			t.Error("неверная точность координат")
		}
		fmt.Fprint(w, `{"hourly":{"time":[1796904000,1796907600],"temperature_2m":[4,null],"wind_speed_10m":[18,10],"weather_code":[3,0]}}`)
	})
	handler.HandleFunc("/met", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.UserAgent() != "Pogoda/1.0 ops@example.org" {
			t.Error("потерян контакт MET")
		}
		w.Header().Set("Expires", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
		fmt.Fprint(w, `{"properties":{"timeseries":[{"time":"2026-12-10T12:00:00Z","data":{"instant":{"details":{"air_temperature":5,"wind_speed":5}}}}]}}`)
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	c := New(time.Second, "ops@example.org")
	c.geoURL, c.forecastURL, c.metURL = server.URL+"/geo", server.URL+"/gfs", server.URL+"/met"
	city, err := c.Resolve(context.Background(), "PL/Варшава")
	if err != nil {
		t.Fatal(err)
	}
	gfs, err := c.Forecast(context.Background(), city)
	if err != nil || len(gfs) != 1 {
		t.Fatalf("GFS: %v %v", gfs, err)
	}
	for i := 0; i < 2; i++ {
		met, err := c.CompareSource(context.Background(), city)
		at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC).Unix()
		if err != nil || met[at].Wind != 18 || met[at].Temperature != 5 {
			t.Fatalf("MET: %v %v", met, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("HTTP-вызовов MET: %d, ожидался один", calls.Load())
	}
}
