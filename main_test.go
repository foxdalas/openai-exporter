package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStringOrBool_UnmarshalJSON(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected StringOrBool
		wantErr  bool
	}{
		{
			name:     "null value",
			input:    `null`,
			expected: "unknown",
			wantErr:  false,
		},
		{
			name:     "string value",
			input:    `"batch_123"`,
			expected: "batch_123",
			wantErr:  false,
		},
		{
			name:     "bool true",
			input:    `true`,
			expected: "true",
			wantErr:  false,
		},
		{
			name:     "bool false",
			input:    `false`,
			expected: "false",
			wantErr:  false,
		},
		{
			name:     "invalid type",
			input:    `123`,
			expected: "",
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var s StringOrBool
			err := json.Unmarshal([]byte(tt.input), &s)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expected, s)
			}
		})
	}
}

func TestFloatOrString_UnmarshalJSON_String(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected FloatOrString
		wantErr  bool
	}{
		{
			name:     "string value",
			input:    "123.45",
			expected: 123.45,
			wantErr:  false,
		},
		{
			name:     "string value many zeros",
			input:    "0.1739150000000000000000000000",
			expected: 0.173915,
			wantErr:  false,
		},
		{
			name:     "int as string",
			input:    "73",
			expected: 73.0,
			wantErr:  false,
		},
		{
			name:     "invalid string value",
			input:    "foo",
			expected: 0,
			wantErr:  true,
		},
		{
			name:     "invalid type",
			input:    `[]`,
			expected: 0,
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var f FloatOrString
			err := json.Unmarshal([]byte(tt.input), &f)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expected, f)
			}
		})
	}
}

func TestFloatOrString_UnmarshalJSON_Float(t *testing.T) {
	tests := []struct {
		name     string
		input    float64
		expected FloatOrString
		wantErr  bool
	}{
		{
			name:     "2 decimals",
			input:    123.45,
			expected: 123.45,
			wantErr:  false,
		},
		{
			name:     "6 decimals",
			input:    0.173915,
			expected: 0.173915,
			wantErr:  false,
		},
		{
			name:     "int",
			input:    73,
			expected: 73.0,
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var f FloatOrString
			b, errMarshal := json.Marshal(tt.input)
			assert.NoError(t, errMarshal)
			err := json.Unmarshal(b, &f)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expected, f)
			}
		})
	}
}

func TestMoney_UnmarshalJSON(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected Money
		wantErr  bool
	}{
		{
			name:  "string value",
			input: `{"currency": "usd", "value": "0.1739150000000000000000000000"}`,
			expected: Money{
				Value:    0.173915,
				Currency: "usd",
			},
			wantErr: false,
		},
		{
			name:  "float64 value",
			input: `{"currency": "usd", "value": 0.173915}`,
			expected: Money{
				Value:    0.173915,
				Currency: "usd",
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var m Money
			err := json.Unmarshal([]byte(tt.input), &m)

			if tt.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.expected, m)
			}
		})
	}
}

func TestDeref(t *testing.T) {
	tests := []struct {
		name     string
		input    *string
		expected string
	}{
		{
			name:     "nil pointer",
			input:    nil,
			expected: "unknown",
		},
		{
			name:     "valid string",
			input:    strPtr("test-value"),
			expected: "test-value",
		},
		{
			name:     "empty string",
			input:    strPtr(""),
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := deref(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestMergeLabels(t *testing.T) {
	base := prometheus.Labels{
		"model":     "gpt-4",
		"operation": "completions",
	}

	result := mergeLabels(base, "token_type", "input")

	assert.Len(t, result, 3)
	assert.Equal(t, "gpt-4", result["model"])
	assert.Equal(t, "completions", result["operation"])
	assert.Equal(t, "input", result["token_type"])

	assert.Len(t, base, 2)
}

func TestUpdateMetric(t *testing.T) {
	usageState = make(map[string]float64)
	lastScrape = 0

	labels := prometheus.Labels{
		"model":        "gpt-4",
		"operation":    "completions",
		"project_id":   "proj-123",
		"project_name": "test-project",
		"user_id":      "user-456",
		"api_key_id":   "key-789",
		"api_key_name": "key-name",
		"batch":        "false",
	}

	now := time.Now().Unix()
	bucketStart := now - 120
	bucketEnd := now - 60

	t.Run("processes completed bucket", func(t *testing.T) {
		usageState = make(map[string]float64)
		updateMetric(labels, "input", bucketStart, bucketEnd, 100.0)
		assert.Len(t, usageState, 1)
	})

	t.Run("skips incomplete bucket", func(t *testing.T) {
		usageState = make(map[string]float64)
		futureEnd := now + 60
		updateMetric(labels, "input", bucketStart, futureEnd, 100.0)
		assert.Len(t, usageState, 0)
	})

	t.Run("skips already processed bucket", func(t *testing.T) {
		usageState = make(map[string]float64)
		updateMetric(labels, "input", bucketStart, bucketEnd, 100.0)
		initialLen := len(usageState)
		updateMetric(labels, "input", bucketStart, bucketEnd, 200.0)
		assert.Len(t, usageState, initialLen)
	})
}

func TestNewExporter(t *testing.T) {
	t.Run("missing OPENAI_SECRET_KEY", func(t *testing.T) {
		t.Setenv("OPENAI_SECRET_KEY", "")
		t.Setenv("OPENAI_ORG_ID", "org-123")

		_, err := NewExporter()
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "OPENAI_SECRET_KEY")
	})

	t.Run("missing OPENAI_ORG_ID", func(t *testing.T) {
		t.Setenv("OPENAI_SECRET_KEY", "sk-test")
		t.Setenv("OPENAI_ORG_ID", "")

		_, err := NewExporter()
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "OPENAI_ORG_ID")
	})

	t.Run("valid environment", func(t *testing.T) {
		t.Setenv("OPENAI_SECRET_KEY", "sk-test")
		t.Setenv("OPENAI_ORG_ID", "org-123")

		exporter, err := NewExporter()
		require.NoError(t, err)
		assert.NotNil(t, exporter)
		assert.NotNil(t, exporter.client)
		assert.Equal(t, "sk-test", exporter.apiKey)
		assert.Equal(t, "org-123", exporter.orgID)
	})
}

func TestEnsureProjectName(t *testing.T) {
	projectNames = make(map[string]string)

	t.Run("empty project id", func(t *testing.T) {
		e := &Exporter{apiKey: "test"}
		result := e.ensureProjectName("")
		assert.Equal(t, "unknown", result)
	})

	t.Run("unknown project id", func(t *testing.T) {
		e := &Exporter{apiKey: "test"}
		result := e.ensureProjectName("unknown")
		assert.Equal(t, "unknown", result)
	})

	t.Run("cached project name", func(t *testing.T) {
		projectNames = make(map[string]string)
		projectNames["proj-123"] = "cached-project"

		e := &Exporter{apiKey: "test"}
		result := e.ensureProjectName("proj-123")
		assert.Equal(t, "cached-project", result)
	})

	t.Run("fetch project name from API", func(t *testing.T) {
		projectNames = make(map[string]string)

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(Project{Name: "fetched-project"})
		}))
		defer server.Close()

		client := &http.Client{}

		req, _ := http.NewRequest("GET", server.URL, nil)
		req.Header.Set("Authorization", "Bearer test-key")

		resp, err := client.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		var proj Project
		err = json.NewDecoder(resp.Body).Decode(&proj)
		require.NoError(t, err)

		assert.Equal(t, "fetched-project", proj.Name)
	})

	t.Run("API error returns unknown", func(t *testing.T) {
		projectNames = make(map[string]string)

		e := &Exporter{
			client: &http.Client{Timeout: 1 * time.Millisecond},
			apiKey: "test-key",
		}

		result := e.ensureProjectName("proj-timeout")
		assert.Equal(t, "unknown", result)
	})
}

func TestEnsureAPIKeyName(t *testing.T) {
	apiKeyNames = make(map[string]string)

	t.Run("empty api key id", func(t *testing.T) {
		e := &Exporter{apiKey: "test"}
		result := e.ensureAPIKeyName("proj-123", "")
		assert.Equal(t, "unknown", result)
	})

	t.Run("unknown api key id", func(t *testing.T) {
		e := &Exporter{apiKey: "test"}
		result := e.ensureAPIKeyName("proj-123", "unknown")
		assert.Equal(t, "unknown", result)
	})

	t.Run("cached api key name", func(t *testing.T) {
		apiKeyNames = make(map[string]string)
		apiKeyNames["key-123"] = "cached-key"

		e := &Exporter{apiKey: "test"}
		result := e.ensureAPIKeyName("proj-123", "key-123")
		assert.Equal(t, "cached-key", result)
	})

	t.Run("fetch api key name from API (parsing only)", func(t *testing.T) {
		apiKeyNames = make(map[string]string)

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(APIKey{Name: "fetched-key"})
		}))
		defer server.Close()

		client := &http.Client{}
		req, _ := http.NewRequest("GET", server.URL, nil)
		req.Header.Set("Authorization", "Bearer test-key")

		resp, err := client.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()

		var k APIKey
		err = json.NewDecoder(resp.Body).Decode(&k)
		require.NoError(t, err)

		assert.Equal(t, "fetched-key", k.Name)
	})

	t.Run("API error returns unknown", func(t *testing.T) {
		apiKeyNames = make(map[string]string)

		e := &Exporter{
			client: &http.Client{Timeout: 1 * time.Millisecond},
			apiKey: "test-key",
		}

		result := e.ensureAPIKeyName("proj-any", "key-timeout")
		assert.Equal(t, "unknown", result)
	})
}

func TestFetchUsageData_ErrorCases(t *testing.T) {
	t.Run("HTTP request error", func(t *testing.T) {
		e := &Exporter{
			client: &http.Client{Timeout: 1 * time.Millisecond},
			apiKey: "test-key",
		}

		endpoint := UsageEndpoint{Path: "completions", Name: "completions"}
		err := e.fetchUsageData(endpoint, 1000, 2000)
		assert.Error(t, err)
	})

	t.Run("invalid JSON response", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("invalid json"))
		}))
		defer server.Close()

		client := &http.Client{
			Transport: &http.Transport{
				Proxy: func(req *http.Request) (*url.URL, error) {
					return url.Parse(server.URL)
				},
			},
		}

		e := &Exporter{
			client: client,
			apiKey: "test-key",
		}

		endpoint := UsageEndpoint{Path: "completions", Name: "completions"}
		err := e.fetchUsageData(endpoint, 1000, 2000)
		assert.Error(t, err)
	})
}

func TestFetchCostData_ErrorCases(t *testing.T) {
	t.Run("HTTP request error", func(t *testing.T) {
		e := &Exporter{
			client: &http.Client{Timeout: 1 * time.Millisecond},
			apiKey: "test-key",
		}

		err := e.fetchCostData(1000, 2000)
		assert.Error(t, err)
	})

	t.Run("invalid JSON response", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("invalid json"))
		}))
		defer server.Close()

		client := &http.Client{
			Transport: &http.Transport{
				Proxy: func(req *http.Request) (*url.URL, error) {
					return url.Parse(server.URL)
				},
			},
		}

		e := &Exporter{
			client: client,
			apiKey: "test-key",
		}

		err := e.fetchCostData(1000, 2000)
		assert.Error(t, err)
	})
}

func strPtr(s string) *string {
	return &s
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// newStubExporter returns an exporter whose HTTP client answers every request locally. Completions requests
// get one bucket echoing the requested window; the returned accessor lists the requested completions windows.
func newStubExporter(t *testing.T) (*Exporter, func() [][2]int64) {
	t.Helper()

	var (
		mu      sync.Mutex
		windows [][2]int64
	)

	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{"object":"page","data":[],"has_more":false}`
		if r.URL.Path == "/v1/organization/usage/completions" {
			q := r.URL.Query()
			var start, end int64
			if _, err := fmt.Sscan(q.Get("start_time"), &start); err != nil {
				return nil, err
			}
			if _, err := fmt.Sscan(q.Get("end_time"), &end); err != nil {
				return nil, err
			}
			mu.Lock()
			windows = append(windows, [2]int64{start, end})
			mu.Unlock()
			body = fmt.Sprintf(`{"object":"page","data":[{"object":"bucket","start_time":%d,"end_time":%d,"results":[`+
				`{"object":"organization.usage.completions.result","input_tokens":100,"model":"gpt-test",`+
				`"project_id":null,"user_id":null,"api_key_id":null,"batch":false}]}],"has_more":false}`, start, end)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})

	e := &Exporter{client: &http.Client{Transport: transport}, apiKey: "test-key", orgID: "test-org"}
	return e, func() [][2]int64 {
		mu.Lock()
		defer mu.Unlock()
		return append([][2]int64(nil), windows...)
	}
}

// setCollectConfig sets the collection flags, replaces sleep with a recorder and resets usage state.
// Everything, including lastScrape, is restored when the test ends.
func setCollectConfig(t *testing.T, interval, delay time.Duration) *[]time.Duration {
	t.Helper()

	oldInterval, oldDelay, oldSleep := *scrapeInterval, *scrapeDelay, sleep
	oldLastScrape := atomic.LoadInt64(&lastScrape)
	stateMu.Lock()
	oldUsageState := usageState
	usageState = make(map[string]float64)
	stateMu.Unlock()

	*scrapeInterval, *scrapeDelay = interval, delay
	sleeps := &[]time.Duration{}
	sleep = func(d time.Duration) { *sleeps = append(*sleeps, d) }

	t.Cleanup(func() {
		*scrapeInterval, *scrapeDelay, sleep = oldInterval, oldDelay, oldSleep
		atomic.StoreInt64(&lastScrape, oldLastScrape)
		stateMu.Lock()
		usageState = oldUsageState
		stateMu.Unlock()
	})
	return sleeps
}

func TestWaitBeforeWindow(t *testing.T) {
	const windowEnd = int64(1_700_000_000)
	delay := 5 * time.Minute
	ready := time.Unix(windowEnd, 0).Add(delay)

	tests := []struct {
		name string
		now  time.Time
		want time.Duration
	}{
		{"before window is settled", ready.Add(-30 * time.Second), 30 * time.Second},
		{"exactly settled", ready, 0},
		{"behind", ready.Add(90 * time.Second), -90 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, waitBeforeWindow(windowEnd, delay, tt.now))
		})
	}
}

func TestUsageLag(t *testing.T) {
	old := atomic.LoadInt64(&lastScrape)
	t.Cleanup(func() { atomic.StoreInt64(&lastScrape, old) })

	now := time.Now().Truncate(time.Second)
	atomic.StoreInt64(&lastScrape, now.Unix()-400)

	assert.Equal(t, 400*time.Second, usageLag(now))
}

// simulateCycle advances a simulated clock through one collection cycle the way collectOnce does.
func simulateCycle(cursor, clock time.Time, step, delay, fetch time.Duration) (time.Time, time.Time) {
	if w := waitBeforeWindow(cursor.Add(step).Unix(), delay, clock); w > 0 {
		clock = clock.Add(w)
	}
	clock = clock.Add(fetch)
	return cursor.Add(step), clock
}

func TestLagDoesNotDriftWithSlowFetches(t *testing.T) {
	const step, delay, fetch = time.Minute, 5 * time.Minute, 3200 * time.Millisecond
	cursor := time.Unix(1_700_000_000, 0)
	clock := cursor.Add(delay)

	for i := range 1000 {
		cursor, clock = simulateCycle(cursor, clock, step, delay, fetch)
		require.Equal(t, delay+fetch, clock.Sub(cursor), "cycle %d", i+1)
	}
}

func TestLagRecoversAfterSlowFetches(t *testing.T) {
	const step, delay = time.Minute, 5 * time.Minute
	cursor := time.Unix(1_700_000_000, 0)
	clock := cursor.Add(delay)

	for range 10 {
		cursor, clock = simulateCycle(cursor, clock, step, delay, 90*time.Second)
	}
	assert.Equal(t, 11*time.Minute, clock.Sub(cursor))

	for range 40 {
		cursor, clock = simulateCycle(cursor, clock, step, delay, 3200*time.Millisecond)
	}
	assert.Equal(t, delay+3200*time.Millisecond, clock.Sub(cursor))
}

func TestCollectOnce_CatchesUpWithoutSleeping(t *testing.T) {
	sleeps := setCollectConfig(t, time.Minute, 5*time.Minute)
	e, windows := newStubExporter(t)

	seed := time.Now().Truncate(time.Minute).Add(-5*time.Minute).Unix() - 600
	atomic.StoreInt64(&lastScrape, seed)

	for range 10 {
		e.collectOnce()
	}

	assert.Empty(t, *sleeps)
	assert.Equal(t, seed+600, atomic.LoadInt64(&lastScrape))

	got := windows()
	sort.Slice(got, func(i, j int) bool { return got[i][0] < got[j][0] })
	want := make([][2]int64, 10)
	for i := range want {
		want[i] = [2]int64{seed + 60*int64(i), seed + 60*int64(i+1)}
	}
	assert.Equal(t, want, got)

	stateMu.RLock()
	defer stateMu.RUnlock()
	assert.Len(t, usageState, 50)
}

func TestCollectOnce_WaitsWhenCaughtUp(t *testing.T) {
	sleeps := setCollectConfig(t, time.Minute, 5*time.Minute)
	e, _ := newStubExporter(t)

	seed := time.Now().Truncate(time.Minute).Add(-5 * time.Minute).Unix()
	atomic.StoreInt64(&lastScrape, seed)

	e.collectOnce()

	require.Len(t, *sleeps, 1)
	d := (*sleeps)[0]
	assert.Greater(t, d, time.Duration(0))
	assert.LessOrEqual(t, d, time.Minute)
	assert.Equal(t, seed+60, atomic.LoadInt64(&lastScrape))
}

func TestLagGauge_Exported(t *testing.T) {
	old := atomic.LoadInt64(&lastScrape)
	t.Cleanup(func() { atomic.StoreInt64(&lastScrape, old) })
	atomic.StoreInt64(&lastScrape, time.Now().Unix()-400)

	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)

	for _, mf := range families {
		if mf.GetName() != "openai_exporter_lag_seconds" {
			continue
		}
		require.Len(t, mf.GetMetric(), 1)
		v := mf.GetMetric()[0].GetGauge().GetValue()
		assert.GreaterOrEqual(t, v, 400.0)
		assert.LessOrEqual(t, v, 405.0)
		return
	}
	t.Fatal("metric openai_exporter_lag_seconds not exported")
}
