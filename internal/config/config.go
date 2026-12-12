// Пакет config читает настройки из YAML и проверяет их до обращения к сети:
// города, расписание рассылки, часовой пояс, способ вывода, параметры погодных
// источников и SMTP-сервера.
package config

import (
	"fmt"
	"io"
	"net/mail"
	"os"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // встроенная база часовых поясов, чтобы LoadLocation работал и на Windows

	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"
)

// Cities — список городов. В YAML его можно задать строкой через запятую или списком.
type Cities []string

// UnmarshalYAML разбирает поле cities: строку делит по запятым, список берёт как есть.
func (c *Cities) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Tag != "!!str" {
			return fmt.Errorf("cities: ожидалась строка")
		}
		// Делим строку "A, B, C" на отдельные города; пробелы уберёт Load.
		*c = strings.Split(n.Value, ",")
	case yaml.SequenceNode:
		// Список YAML декодируем напрямую в []string.
		return n.Decode((*[]string)(c))
	default:
		return fmt.Errorf("cities: ожидалась строка или список")
	}
	return nil
}

// Config — все настройки приложения.
type Config struct {
	Cities     Cities         `yaml:"cities"`
	Schedule   string         `yaml:"schedule"`
	Timezone   string         `yaml:"timezone"`
	RunOnStart bool           `yaml:"run_on_start"` // устарело: сводка при запуске выдаётся всегда; поле оставлено для совместимости
	Output     string         `yaml:"output"`
	Weather    Weather        `yaml:"weather"`
	SMTP       SMTP           `yaml:"smtp"`
	Location   *time.Location `yaml:"-"` // часовой пояс, загруженный по Timezone
	Specs      []string       `yaml:"-"` // выражения cron из 5 полей, полученные из Schedule
}

// Weather — тайм-аут запросов, пороги сверки двух источников и контакт для MET Norway.
type Weather struct {
	Timeout       time.Duration `yaml:"timeout"`
	TempTolerance float64       `yaml:"temperature_tolerance_c"`
	WindTolerance float64       `yaml:"wind_tolerance_kmh"`
	METContact    string        `yaml:"met_contact"`
}

// SMTP — параметры почтового сервера. Пароль хранится не в YAML, а в переменной окружения PasswordEnv.
type SMTP struct {
	Host        string   `yaml:"host"`
	Port        int      `yaml:"port"`
	Security    string   `yaml:"security"`
	From        string   `yaml:"from"`
	To          []string `yaml:"to"`
	Username    string   `yaml:"username"`
	PasswordEnv string   `yaml:"password_env"`
}

// cronParser понимает стандартный cron из пяти полей: минута, час, день месяца, месяц, день недели.
var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// clock — время суток в виде ЧЧ:ММ для упрощённой записи расписания.
var clock = regexp.MustCompile(`^([01]?\d|2[0-3]):([0-5]\d)$`)

// parseSchedule превращает поле schedule в набор выражений cron.
// Поддерживаются три формы:
//   - полный cron:          "0 9-23/2 * * *"
//   - короткий cron:        "0 9-23/2" (минута и час, остальные поля — каждый день);
//   - список времени суток: "08:00, 13:00, 19:30".
func parseSchedule(s string) ([]string, error) {
	// Форма со временем суток распознаётся по двоеточию.
	if strings.Contains(s, ":") {
		var specs []string
		for _, item := range strings.Split(s, ",") {
			item = strings.TrimSpace(item)
			m := clock.FindStringSubmatch(item)
			if m == nil {
				return nil, fmt.Errorf("время %q: используйте формат ЧЧ:ММ", item)
			}
			// "08:30" -> "30 8 * * *": каждый день в 08:30.
			specs = append(specs, fmt.Sprintf("%s %s * * *", m[2], m[1]))
		}
		return specs, nil
	}
	fields := strings.Fields(s)
	switch len(fields) {
	case 2:
		// Короткая запись: дополняем до ежедневного расписания.
		fields = append(fields, "*", "*", "*")
	case 5:
	default:
		return nil, fmt.Errorf("нужны пять полей cron, «минута час» или список ЧЧ:ММ")
	}
	spec := strings.Join(fields, " ")
	// Проверяем выражение тем же разборщиком, что использует планировщик.
	if _, err := cronParser.Parse(spec); err != nil {
		return nil, err
	}
	return []string{spec}, nil
}

// Load читает YAML из r, подставляет значения по умолчанию и проверяет настройки.
func Load(r io.Reader) (Config, error) {
	// Значения по умолчанию; YAML перекрывает только указанные поля.
	c := Config{Timezone: "UTC", Output: "console",
		Weather: Weather{Timeout: 12 * time.Second, TempTolerance: 3, WindTolerance: 15},
		SMTP:    SMTP{Port: 587, Security: "starttls", PasswordEnv: "POGODA_SMTP_PASSWORD"}}
	d := yaml.NewDecoder(r)
	// Неизвестные ключи считаем ошибкой, чтобы опечатка в имени поля не прошла молча.
	d.KnownFields(true)
	if err := d.Decode(&c); err != nil {
		return c, err
	}
	// Второй документ в файле не допускается.
	var extra yaml.Node
	if err := d.Decode(&extra); err != io.EOF {
		return c, fmt.Errorf("ожидался один документ YAML")
	}

	// Нормализуем города: убираем пробелы и повторы без учёта регистра.
	seen := map[string]bool{}
	var cities Cities
	for _, item := range c.Cities {
		if strings.Count(item, "/") > 1 {
			return c, fmt.Errorf("город %q: используйте страна/город", item)
		}
		parts := strings.Split(item, "/")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
			if parts[i] == "" || strings.ContainsAny(parts[i], "\r\n") {
				return c, fmt.Errorf("некорректный город %q", item)
			}
		}
		item = strings.Join(parts, "/")
		k := strings.ToLower(item)
		if !seen[k] {
			cities = append(cities, item)
			seen[k] = true
		}
	}
	if len(cities) == 0 {
		return c, fmt.Errorf("укажите хотя бы один город")
	}
	c.Cities = cities

	// Загружаем часовой пояс, в котором считается расписание.
	var err error
	c.Location, err = time.LoadLocation(c.Timezone)
	if err != nil {
		return c, fmt.Errorf("timezone: %w", err)
	}

	// Пустое расписание означает однократный запуск.
	c.Schedule = strings.TrimSpace(c.Schedule)
	if c.Schedule != "" {
		if c.Specs, err = parseSchedule(c.Schedule); err != nil {
			return c, fmt.Errorf("schedule: %w", err)
		}
	}

	if c.Weather.Timeout <= 0 || c.Weather.Timeout > time.Minute ||
		!(c.Weather.TempTolerance > 0 && c.Weather.TempTolerance <= 50) ||
		!(c.Weather.WindTolerance > 0 && c.Weather.WindTolerance <= 150) {
		return c, fmt.Errorf("некорректные тайм-аут или пороги сверки")
	}
	// Переменная окружения имеет приоритет над контактом MET из файла.
	if v := strings.TrimSpace(os.Getenv("POGODA_MET_CONTACT")); v != "" {
		c.Weather.METContact = v
	}
	if strings.ContainsAny(c.Weather.METContact, "\r\n") {
		return c, fmt.Errorf("некорректный контакт MET")
	}

	// Параметры SMTP проверяем, только если сводку нужно отправлять почтой.
	switch c.Output {
	case "console":
	case "email", "both":
		s := &c.SMTP
		if s.Host == "" || strings.ContainsAny(s.Host, " /\\\r\n") || s.Port < 1 || s.Port > 65535 ||
			(s.Security != "tls" && s.Security != "starttls") || len(s.To) == 0 {
			return c, fmt.Errorf("укажите smtp.host, port, security, from и to")
		}
		// Каждый адрес должен быть «голым» адресом без имени и переводов строк (защита от подмены заголовков).
		for _, addr := range append([]string{s.From}, s.To...) {
			a, e := mail.ParseAddress(addr)
			if e != nil || a.Address != addr || strings.ContainsAny(addr, "\r\n") {
				return c, fmt.Errorf("некорректный почтовый адрес %q", addr)
			}
		}
		// При заданном логине пароль обязан быть в переменной окружения с допустимым именем.
		if s.Username != "" && (!regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(s.PasswordEnv) ||
			os.Getenv(s.PasswordEnv) == "") {
			return c, fmt.Errorf("задайте пароль SMTP в переменной %s", s.PasswordEnv)
		}
	default:
		return c, fmt.Errorf("output: допустимы console, email и both")
	}
	return c, nil
}
