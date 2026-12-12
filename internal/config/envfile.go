// Файл envfile.go загружает переменные окружения из файла вида KEY=VALUE
// (например, smtp.env с паролем SMTP), чтобы не задавать их вручную перед запуском.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// LoadEnvFile читает файл path и устанавливает переменные окружения из строк KEY=VALUE.
// Пустые строки и строки с # пропускаются, кавычки вокруг значения снимаются,
// префикс "export " допускается. Уже заданные в окружении переменные не перезаписываются.
// Отсутствие файла ошибкой не считается: возвращается false.
func LoadEnvFile(path string) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if n == 1 {
			// Убираем BOM, который добавляют некоторые редакторы Windows.
			line = strings.TrimPrefix(line, "\uFEFF")
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || key == "" {
			return true, fmt.Errorf("%s, строка %d: ожидалось KEY=VALUE", path, n)
		}
		// Снимаем парные кавычки: "pass" или 'pass'.
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		// Переменная из окружения важнее файла.
		if _, set := os.LookupEnv(key); !set {
			if err := os.Setenv(key, value); err != nil {
				return true, err
			}
		}
	}
	return true, sc.Err()
}
