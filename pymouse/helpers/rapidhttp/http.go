package rapidhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"pymouse/pymouse/config"
	"strings"
	"sync"
	"time"

	"github.com/imroc/req/v3"
	"github.com/sirupsen/logrus"
)

const defaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

var (
	HTTPTransport http.RoundTripper
	HTTPClient    *http.Client

	setupOnce sync.Once
)

// browserTransport garante um User-Agent de navegador quando quem chama não define um.
type browserTransport struct {
	base http.RoundTripper
}

func (t browserTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("User-Agent") == "" {
		r = r.Clone(r.Context())
		r.Header.Set("User-Agent", defaultUserAgent)
	}
	return t.base.RoundTrip(r)
}

func setup() {
	// ImpersonateChrome imita o TLS e o HTTP/2 do Chrome.
	client := req.C().
		ImpersonateChrome().
		DisableAutoDecode().
		EnableInsecureSkipVerify() // mesmo comportamento do código anterior

	if config.Socks5Proxy != "" {
		if _, err := url.Parse(config.Socks5Proxy); err != nil {
			logrus.Errorf("An error occurred while parsing your proxy while trying to configure the common HTTPClient: %v", err)
		} else {
			client.SetProxyURL(config.Socks5Proxy)
		}
	}

	HTTPTransport = browserTransport{base: client.GetTransport()}
	// Sem cookie jar: nenhuma sessão é compartilhada entre requisições.
	HTTPClient = &http.Client{
		Transport: HTTPTransport,
		Timeout:   15 * time.Second,
	}
}

func GetHTTPTransport() http.RoundTripper {
	setupOnce.Do(setup)
	return HTTPTransport
}

func GetHTTPClient() *http.Client {
	setupOnce.Do(setup)
	return HTTPClient
}

func Request(Client *http.Client, HTTPParams HTTPStruct) (*http.Response, error) {
	if Client == nil {
		logrus.Error("HTTP Client is not found.")
		return nil, fmt.Errorf("HTTP Client was not Passed to the Request Function to Process")
	}

	parsedURL := HTTPParams.URL
	ctx := HTTPParams.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.Contains(HTTPParams.Method, "GET") && HTTPParams.GETParams != nil {
		params := url.Values{}
		for k, v := range HTTPParams.GETParams.Params {
			params.Add(k, v)
		}
		if len(params) > 0 {
			parsedURL += "?" + params.Encode()
		}
	}

	if strings.Contains(HTTPParams.Method, "POST") && HTTPParams.POSTParams != nil {
		jsonData, err := json.Marshal(HTTPParams.POSTParams.Json)
		if err != nil {
			logrus.Errorf("Error in Marshaling POSTParams: %v", err)
			return nil, err
		}
		request, err := http.NewRequestWithContext(ctx, HTTPParams.Method, parsedURL, bytes.NewBuffer(jsonData))
		if err != nil {
			logrus.Errorf("Error in creating a new request: %v", err)
			return nil, err
		}
		for k, v := range HTTPParams.Headers {
			request.Header.Set(k, v)
		}
		return Client.Do(request)
	}

	request, err := http.NewRequestWithContext(ctx, HTTPParams.Method, parsedURL, nil)
	if err != nil {
		logrus.Errorf("Error in creating a new request: %v", err)
		return nil, err
	}
	for k, v := range HTTPParams.Headers {
		request.Header.Set(k, v)
	}
	return Client.Do(request)
}
