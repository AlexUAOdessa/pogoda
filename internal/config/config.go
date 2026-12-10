// Пакет config читает настройки и проверяет их до обращения к сети.
package config

import (
	"fmt"
	"io"
	"net/mail"
	"os"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"
)

type Cities []string

func (c *Cities) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Tag != "!!str" {
			return fmt.Errorf("cities: ожидалась строка")
		}
		*c = strings.Split(n.Value, ",")
	case yaml.SequenceNode:
		return n.Decode((*[]string)(c))
	default:
		return fmt.Errorf("cities: ожидалась строка или список")
	}
	return nil
}

type Config struct {
	Cities     Cities         `yaml:"cities"`
	Schedule   string         `yaml:"schedule"`
	Timezone   string         `yaml:"timezone"`
	RunOnStart bool           `yaml:"run_on_start"`
	Output     string         `yaml:"output"`
	Weather    Weather        `yaml:"weather"`
	SMTP       SMTP           `yaml:"smtp"`
	Location   *time.Location `yaml:"-"`
}

type Weather struct {
	Timeout       time.Duration `yaml:"timeout"`
	TempTolerance float64       `yaml:"temperature_tolerance_c"`
	WindTolerance float64       `yaml:"wind_tolerance_kmh"`
	METContact    string        `yaml:"met_contact"`
}

type SMTP struct {
	Host        string   `yaml:"host"`
	Port        int      `yaml:"port"`
	Security    string   `yaml:"security"`
	From        string   `yaml:"from"`
	To          []string `yaml:"to"`
	Username    string   `yaml:"username"`
	PasswordEnv string   `yaml:"password_env"`
}

func Load(r io.Reader) (Config, error) {
	c := Config{Timezone: "UTC", RunOnStart: true, Output: "console",
		Weather: Weather{Timeout: 12 * time.Second, TempTolerance: 3, WindTolerance: 15},
		SMTP:    SMTP{Port: 587, Security: "starttls", PasswordEnv: "POGODA_SMTP_PASSWORD"}}
	d := yaml.NewDecoder(r)
	d.KnownFields(true)
	if err := d.Decode(&c); err != nil {
		return c, err
	}
	var extra yaml.Node
	if err := d.Decode(&extra); err != io.EOF {
		return c, fmt.Errorf("ожидался один документ YAML")
	}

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
	var err error
	c.Location, err = time.LoadLocation(c.Timezone)
	if err != nil {
		return c, fmt.Errorf("timezone: %w", err)
	}
	c.Schedule = strings.TrimSpace(c.Schedule)
	if c.Schedule != "" {
		if len(strings.Fields(c.Schedule)) != 5 {
			return c, fmt.Errorf("schedule: нужны пять полей cron")
		}
		if _, err = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow).Parse(c.Schedule); err != nil {
			return c, fmt.Errorf("schedule: %w", err)
		}
	}
	if c.Weather.Timeout <= 0 || c.Weather.Timeout > time.Minute ||
		!(c.Weather.TempTolerance > 0 && c.Weather.TempTolerance <= 50) ||
		!(c.Weather.WindTolerance > 0 && c.Weather.WindTolerance <= 150) {
		return c, fmt.Errorf("некорректные тайм-аут или пороги сверки")
	}
	if v := strings.TrimSpace(os.Getenv("POGODA_MET_CONTACT")); v != "" {
		c.Weather.METContact = v
	}
	if strings.ContainsAny(c.Weather.METContact, "\r\n") {
		return c, fmt.Errorf("некорректный контакт MET")
	}
	switch c.Output {
	case "console":
	case "email", "both":
		s := &c.SMTP
		if s.Host == "" || strings.ContainsAny(s.Host, " /\\\r\n") || s.Port < 1 || s.Port > 65535 ||
			(s.Security != "tls" && s.Security != "starttls") || len(s.To) == 0 {
			return c, fmt.Errorf("укажите smtp.host, port, security, from и to")
		}
		for _, addr := range append([]string{s.From}, s.To...) {
			a, e := mail.ParseAddress(addr)
			if e != nil || a.Address != addr || strings.ContainsAny(addr, "\r\n") {
				return c, fmt.Errorf("некорректный почтовый адрес %q", addr)
			}
		}
		if s.Username != "" && (!regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(s.PasswordEnv) ||
			os.Getenv(s.PasswordEnv) == "") {
			return c, fmt.Errorf("задайте пароль SMTP в переменной %s", s.PasswordEnv)
		}
	default:
		return c, fmt.Errorf("output: допустимы console, email и both")
	}
	return c, nil
}
