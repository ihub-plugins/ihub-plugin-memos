package main

import (
	"os"
	"path/filepath"
	"strings"

	kit "ihub-plugin-memos/kit"
)

const (
	instanceKey = "IHUB_MEMOS_INSTANCE"
	tokenKey    = "IHUB_MEMOS_TOKEN"
)

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// configDir mirrors memos_impl.py: IHUB_SETTINGS_FILE parent > IHUB_CONFIG_DIR > host config root (~/.ihub).
func configDir() string {
	if explicit := strings.TrimSpace(os.Getenv("IHUB_SETTINGS_FILE")); explicit != "" {
		parent := filepath.Dir(expandHome(explicit))
		if parent != "" {
			return parent
		}
	}
	return kit.ConfigRoot()
}

func envFilePath() string {
	return filepath.Join(configDir(), ".env")
}

func readEnvFile(path string) (map[string]string, []string) {
	env := make(map[string]string)
	var order []string
	raw, err := os.ReadFile(path)
	if err != nil {
		return env, order
	}
	for _, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		value = strings.Trim(value, `"`)
		value = strings.Trim(value, `'`)
		if _, exists := env[key]; !exists {
			order = append(order, key)
		}
		env[key] = value
	}
	return env, order
}

func writeEnvFile(path string, values map[string]string, order []string) error {
	seen := make(map[string]bool, len(order))
	lines := make([]string, 0, len(values))
	for _, k := range order {
		if seen[k] {
			continue
		}
		seen[k] = true
		if v, ok := values[k]; ok {
			lines = append(lines, k+"="+v)
		}
	}
	return kit.WriteFileAtomic(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

func getCredentials() (instance, token, path string) {
	path = envFilePath()
	env, _ := readEnvFile(path)
	instance = strings.TrimRight(strings.TrimSpace(env[instanceKey]), "/")
	token = strings.TrimSpace(env[tokenKey])
	return instance, token, path
}

func isConfigured() bool {
	instance, token, _ := getCredentials()
	return instance != "" && token != ""
}

func configSummary() map[string]any {
	instance, token, path := getCredentials()
	return map[string]any{
		"configured":  instance != "" && token != "",
		"instance":    instance,
		"config_path": path,
		"token_set":   token != "",
	}
}

type toolError struct {
	message string
	hint    string
}

func (e *toolError) Error() string { return e.message }

func resolveTestCredentials(rawInstance, rawToken, locale string) (string, string, error) {
	savedInstance, savedToken, _ := getCredentials()
	instance := strings.TrimRight(strings.TrimSpace(rawInstance), "/")
	if instance == "" {
		instance = savedInstance
	}
	token := strings.TrimSpace(rawToken)
	if token == "" {
		token = savedToken
	}
	if instance == "" || token == "" {
		return "", "", &toolError{message: tr(locale, "err.need_both", nil)}
	}
	if !strings.HasPrefix(instance, "http://") && !strings.HasPrefix(instance, "https://") {
		return "", "", &toolError{message: tr(locale, "err.need_scheme", nil)}
	}
	return instance, token, nil
}

func saveAuth(rawInstance, rawToken, locale string) (map[string]any, error) {
	path := envFilePath()
	env, order := readEnvFile(path)

	instance := strings.TrimRight(strings.TrimSpace(rawInstance), "/")
	token := strings.TrimSpace(rawToken)
	if token == "" {
		if existing := strings.TrimSpace(env[tokenKey]); existing != "" {
			token = existing
		}
	}
	if instance == "" || token == "" {
		return nil, &toolError{message: tr(locale, "err.need_both", nil)}
	}
	if !strings.HasPrefix(instance, "http://") && !strings.HasPrefix(instance, "https://") {
		return nil, &toolError{message: tr(locale, "err.need_scheme", nil)}
	}

	if _, ok := env[instanceKey]; !ok {
		order = append(order, instanceKey)
	}
	if _, ok := env[tokenKey]; !ok {
		order = append(order, tokenKey)
	}
	env[instanceKey] = instance
	env[tokenKey] = token
	if err := writeEnvFile(path, env, order); err != nil {
		return nil, &toolError{message: err.Error()}
	}
	return map[string]any{
		"configured":  true,
		"instance":    instance,
		"config_path": path,
	}, nil
}
