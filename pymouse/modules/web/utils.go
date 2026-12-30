package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"pymouse/pymouse/helpers/rapidhttp"
)

const ipinfoURL = "https://ipinfo.io/%s/json"
const whoisTimeout = 30 * time.Second

// encodeIP codifica um endereço IP usando base64 url-safe sem padding.
func encodeIP(value string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}

// decodeIP decodifica um endereço IP codificado em base64 url-safe (com ou sem padding).
func decodeIP(value string) (string, error) {
	if len(value)%4 != 0 {
		value += strings.Repeat("=", 4-len(value)%4)
	}
	data, err := base64.URLEncoding.DecodeString(value)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// fetchIPInfo consulta as informações de um IP ou domínio na ipinfo.io.
func fetchIPInfo(target string) (map[string]any, error) {
	httpClient := rapidhttp.GetHTTPClient()
	requestURL := fmt.Sprintf(ipinfoURL, url.PathEscape(target))
	r, err := rapidhttp.Request(httpClient, rapidhttp.HTTPStruct{
		Method: "GET",
		URL:    requestURL,
	})
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ipinfo.io returned status %d", r.StatusCode)
	}
	var data map[string]any
	if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
		return nil, err
	}
	delete(data, "readme")
	return data, nil
}

// normalizeURL normaliza uma URL: esquema padrão https, remove fragmento,
// limpa a barra final do caminho. Retorna string vazia se for inválida.
func normalizeURL(value string) string {
	candidate := strings.TrimSpace(value)
	if candidate == "" {
		return ""
	}
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	parsed, err := url.Parse(candidate)
	if err != nil || parsed.Host == "" {
		return ""
	}
	parsed.Fragment = ""
	path := parsed.EscapedPath()
	if path == "" {
		path = "/"
	} else {
		path = strings.TrimRight(path, "/")
		if path == "" {
			path = "/"
		}
	}
	parsed.Path = path
	parsed.RawPath = ""
	return parsed.String()
}

// extractHostname extrai o nome do host de uma URL ou de um domínio plano.
func extractHostname(value string) string {
	parsed, err := url.Parse(value)
	if err == nil && parsed.Hostname() != "" {
		return parsed.Hostname()
	}
	if err == nil && parsed.Scheme != "" {
		return ""
	}
	parsed, err = url.Parse("http://" + value)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

// normalizeDomain valida e normaliza um nome de domínio. Retorna string vazia se inválido.
func normalizeDomain(value string) string {
	if value == "" {
		return ""
	}
	host := extractHostname(value)
	if host == "" {
		return ""
	}
	if net.ParseIP(host) != nil {
		return ""
	}
	// Comprimento total do domínio: 1 a 253 caracteres (sem lookahead, que o Go regexp não suporta).
	if len(host) < 1 || len(host) > 253 {
		return ""
	}
	// Cada label: começa e termina com alfanumérico, 1 a 63 caracteres, apenas [a-zA-Z0-9-].
	// Não usa lookahead/lookbehind (não suportados pelo regexp do Go).
	labelPattern := regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	domainPattern := regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)*[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	if !domainPattern.MatchString(host) {
		return ""
	}
	if !strings.Contains(host, ".") && host != "localhost" {
		return ""
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if !labelPattern.MatchString(label) {
			return ""
		}
	}
	if isAllDigits(labels[len(labels)-1]) {
		return ""
	}
	return strings.ToLower(host)
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// queryWhois consulta WHOIS de um domínio. Tenta o comando whois do sistema
// primeiro; se não estiver disponível, faz a consulta via TCP na porta 43
// (servidor whois.iana.org para descobrir o servidor do TLD, depois consulta
// esse servidor).
func queryWhois(domain string) (string, error) {
	if output, err := queryWhoisSystem(domain); err == nil {
		return output, nil
	}
	return queryWhoisTCP(domain)
}

// queryWhoisSystem executa o comando whois do sistema com timeout de 30s.
func queryWhoisSystem(domain string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), whoisTimeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, "whois", domain).Output()
	if err != nil {
		return "", err
	}
	return string(output), nil
}

// queryWhoisTCP consulta WHOIS via TCP na porta 43 sem depender do comando
// whois do sistema. Consulta a IANA para descobrir o servidor do TLD e depois
// consulta esse servidor.
func queryWhoisTCP(domain string) (string, error) {
	whoisServer, err := findWhoisServer(domain)
	if err != nil {
		whoisServer = "whois.iana.org"
	}

	ctx, cancel := context.WithTimeout(context.Background(), whoisTimeout)
	defer cancel()

	dialer := &net.Dialer{Timeout: whoisTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(whoisServer, "43"))
	if err != nil {
		return "", err
	}
	defer conn.Close()

	conn.SetDeadline(time.Now().Add(whoisTimeout))
	if _, err := fmt.Fprintf(conn, "%s\r\n", domain); err != nil {
		return "", err
	}

	var buf strings.Builder
	if _, err := io.Copy(&buf, conn); err != nil {
		return buf.String(), nil
	}
	return buf.String(), nil
}

// findWhoisServer consulta a IANA para descobrir o servidor whois responsável
// pelo TLD do domínio. Retorna o endereço do servidor ou erro se não encontrar.
func findWhoisServer(domain string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), whoisTimeout)
	defer cancel()

	dialer := &net.Dialer{Timeout: whoisTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", "whois.iana.org:43")
	if err != nil {
		return "", err
	}
	defer conn.Close()

	conn.SetDeadline(time.Now().Add(whoisTimeout))
	if _, err := fmt.Fprintf(conn, "%s\r\n", domain); err != nil {
		return "", err
	}

	var buf strings.Builder
	if _, err := io.Copy(&buf, conn); err != nil {
		return "", err
	}
	response := buf.String()

	// Procura por linhas como "whois: whois.verisign-grs.com" ou "refer: whois.verisign-grs.com"
	re := regexp.MustCompile(`(?im)^\s*(?:whois|refer):\s*(\S+)\s*$`)
	matches := re.FindStringSubmatch(response)
	if len(matches) > 1 && matches[1] != "" {
		return matches[1], nil
	}
	return "", fmt.Errorf("no whois server found for %s", domain)
}

// parseWhoisOutput extrai os campos relevantes da saída do whois.
func parseWhoisOutput(output string) map[string]string {
	info := map[string]string{}
	if domainName := regexp.MustCompile(`(?i)Domain Name:\s*(.*)`).FindStringSubmatch(output); len(domainName) > 1 {
		info["Domain Name"] = strings.TrimSpace(domainName[1])
	}
	if registrar := regexp.MustCompile(`(?i)Registrar:\s*(.*)`).FindStringSubmatch(output); len(registrar) > 1 {
		info["Registrar"] = strings.TrimSpace(registrar[1])
	}
	if creationDate := regexp.MustCompile(`(?i)Creation Date:\s*(.*)`).FindStringSubmatch(output); len(creationDate) > 1 {
		info["Creation Date"] = strings.TrimSpace(creationDate[1])
	}
	if expirationDate := regexp.MustCompile(`(?i)Registry Expiry Date:\s*(.*)`).FindStringSubmatch(output); len(expirationDate) > 1 {
		info["Expiration Date"] = strings.TrimSpace(expirationDate[1])
	}
	nameServers := regexp.MustCompile(`(?i)Name Server:\s*(.*)`).FindAllStringSubmatch(output, -1)
	servers := []string{}
	for _, ns := range nameServers {
		if len(ns) > 1 {
			servers = append(servers, strings.TrimSpace(ns[1]))
		}
	}
	if len(servers) > 0 {
		info["Name Servers"] = strings.Join(servers, ", ")
	}
	return info
}

// getIPsFromString resolve uma string para um ou mais endereços IP. Se for
// um IP válido, retorna ele próprio; caso contrário tenta resolver via DNS.
func getIPsFromString(value string) []string {
	value = strings.TrimSpace(value)
	if ip := net.ParseIP(value); ip != nil {
		return []string{ip.String()}
	}
	host := extractHostname(value)
	if host == "" {
		host = value
	}
	if ip := net.ParseIP(host); ip != nil {
		return []string{ip.String()}
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	return out
}
