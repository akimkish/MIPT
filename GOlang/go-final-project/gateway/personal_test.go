package main

import (
	"bytes"
	"crypto/rand"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// Запускать только на отдельном локальном стенде. Создаёт две тестовые учётные записи.
func TestPersonalJournals(t *testing.T) {
	if os.Getenv("TEST_PERSONAL_COMPOSE") != "1" {
		t.Skip("requires isolated Compose")
	}
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	call := func(token, path, body string, want int) string {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req, err := http.NewRequest(method, "http://127.0.0.1:8080/"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", "application/json")
		if strings.HasSuffix(path, "csv") {
			req.Header.Set("Content-Type", "text/csv")
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want {
			t.Fatalf("%s: %d want %d", path, res.StatusCode, want)
		}
		return string(data)
	}
	account := func() string {
		var seed [20]byte
		if _, err := rand.Read(seed[:]); err != nil {
			t.Fatal(err)
		}
		body := fmt.Sprintf(`{"username":"test-%x","password":"%x"}`, seed[:6], seed[6:])
		call("", "auth/register", body, 201)
		var login struct{ Token string }
		if json.Unmarshal([]byte(call("", "auth/login", body, 200)), &login) != nil || login.Token == "" {
			t.Fatal("login")
		}
		return login.Token
	}
	a, b := account(), account()
	const tx = "api/transactions"
	const report = "api/reports/summary?from=2025-09-10&to=2025-09-11&details=true"
	for _, path := range []string{tx, tx + "/csv", "api/budgets", report} {
		call("", path, "", 401)
	}
	for _, path := range []string{tx, tx + "/bulk", tx + "/csv", "api/budgets"} {
		call("", path, "{}", 401)
	}
	if call(a, tx, "", 200) != "[]" {
		t.Fatal("legacy data visible")
	}
	call(a, "api/budgets", `{"category":"food","limit":200}`, 201)
	call(b, "api/budgets", `{"category":"food","limit":10}`, 201)
	text := "amount,category,description,date\n100,food,\"a,\"\"b\"\"\nc\",2025-09-10\nbad\n101,food,,2025-09-11\n"
	got := call(a, tx+"/csv", text, 200)
	if !strings.Contains(got, `"accepted":1,"rejected":2`) || !strings.Contains(got, `"index":4`) || !strings.Contains(got, `"index":5`) {
		t.Fatal(got)
	}
	call(a, tx, `{"amount":50,"category":"food","date":"2025-09-11"}`, 201)
	call(a, tx, `{"amount":20,"category":"travel","date":"2025-09-11"}`, 201)
	for _, date := range []string{"2025-09-09", "2025-09-12"} {
		call(a, tx, fmt.Sprintf(`{"amount":1,"category":"travel","date":"%s"}`, date), 201)
	}
	if call(b, tx, "", 200) != "[]" {
		t.Fatal("cross-owner read")
	}
	if !strings.Contains(call(b, tx+"/bulk?workers=1", `[{"amount":10,"category":"food","date":"2025-09-10"},{"amount":1,"category":"food","date":"2025-09-10"}]`, 200), `"accepted":1,"rejected":1`) {
		t.Fatal("bulk")
	}
	for i := 0; i < 2; i++ {
		if got := call(a, report, "", 200); got != `{"totals":{"food":150,"travel":20},"total":170,"percentages":{"food":75}}` {
			t.Fatal(got)
		}
		if got := call(b, report, "", 200); got != `{"totals":{"food":10},"total":10,"percentages":{"food":100}}` {
			t.Fatal(got)
		}
	}
	raw := call(a, tx+"/csv", "", 200)
	rows, err := csv.NewReader(bytes.NewBufferString(raw)).ReadAll()
	if err != nil || len(rows) != 6 || rows[4][2] != "a,\"b\"\nc" {
		t.Fatal(rows, err)
	}
	if strings.Contains(call(b, tx+"/csv", "", 200), "travel") {
		t.Fatal("export scope")
	}
}
