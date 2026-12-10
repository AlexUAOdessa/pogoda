package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	for _, cities := range []string{`cities: "Украина/Киев, PL/Варшава"`, `cities: ["Украина/Киев", "PL/Варшава"]`} {
		c, err := Load(strings.NewReader(cities + "\nschedule: '30 7 * * 1-5'\nweather:\n  timeout: 8s\n"))
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Cities) != 2 || c.Weather.Timeout != 8*time.Second {
			t.Fatalf("неверная конфигурация: %+v", c)
		}
	}
	for _, bad := range []string{"cities: [PL/]", "cities: [Львов]\nschedule: '60 7 * * *'", "cities: [Львов]\nunknown: x"} {
		if _, err := Load(strings.NewReader(bad)); err == nil {
			t.Fatalf("принят ошибочный YAML: %s", bad)
		}
	}
}
