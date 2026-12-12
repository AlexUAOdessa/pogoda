// Тесты пакета config: разбор городов, расписания и отказ на ошибочных настройках.
package config

import (
	"os"
	"strings"
	"testing"
	"time"
)

// TestLoad проверяет, что корректный YAML принимается, а ошибочный — отвергается.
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

// TestSchedule проверяет три формы расписания: полный cron, короткий cron и список ЧЧ:ММ.
func TestSchedule(t *testing.T) {
	cases := map[string][]string{
		"0 9-23/2 * * *":     {"0 9-23/2 * * *"},
		"0 9-23/2":           {"0 9-23/2 * * *"},
		"08:00, 13:30, 9:05": {"00 08 * * *", "30 13 * * *", "05 9 * * *"},
	}
	for in, want := range cases {
		// Разбираем расписание так же, как это делает Load.
		got, err := parseSchedule(in)
		if err != nil || strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%q: получено %v, %v; ожидалось %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"25:00", "08:00, x", "0", "0 9 *"} {
		if _, err := parseSchedule(bad); err == nil {
			t.Errorf("принято ошибочное расписание %q", bad)
		}
	}
}

// TestLoadEnvFile проверяет чтение KEY=VALUE, снятие кавычек и приоритет уже заданных переменных.
func TestLoadEnvFile(t *testing.T) {
	path := t.TempDir() + "/smtp.env"
	content := "\uFEFF# комментарий\nPOGODA_T1=\"secret\"\nexport POGODA_T2='x y'\nPOGODA_T3=from-file\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("POGODA_T3", "from-env")
	// Загружаем файл: T1 и T2 появятся, T3 останется из окружения.
	found, err := LoadEnvFile(path)
	if err != nil || !found {
		t.Fatalf("LoadEnvFile: %v %v", found, err)
	}
	defer os.Unsetenv("POGODA_T1")
	defer os.Unsetenv("POGODA_T2")
	if os.Getenv("POGODA_T1") != "secret" || os.Getenv("POGODA_T2") != "x y" || os.Getenv("POGODA_T3") != "from-env" {
		t.Fatalf("неверные значения: %q %q %q", os.Getenv("POGODA_T1"), os.Getenv("POGODA_T2"), os.Getenv("POGODA_T3"))
	}
	// Отсутствующий файл — не ошибка.
	if found, err := LoadEnvFile(path + ".none"); found || err != nil {
		t.Fatalf("отсутствующий файл: %v %v", found, err)
	}
}
