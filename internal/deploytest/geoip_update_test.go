package deploytest

import (
	"compress/gzip"
	"crypto/md5"
	"crypto/sha1"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func geoipFixture(t *testing.T) (dir, db, status, textDir, envFile string) {
	t.Helper()
	dir = t.TempDir()
	geo := filepath.Join(dir, "geoip")
	textDir = filepath.Join(dir, "textfile")
	if err := os.MkdirAll(geo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(textDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	db = filepath.Join(geo, "dbip-country-lite.mmdb")
	status = filepath.Join(dir, "state/geoip.prom")
	envFile = filepath.Join(dir, "app.env")
	if err := os.WriteFile(envFile, []byte("APP_ENV=production\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("../../scripts/update-geoip.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "scripts/update-geoip.sh")
	write(t, script, string(src))
	return dir, db, status, textDir, envFile
}

func serveGeoip(t *testing.T, payload []byte, sha, md string, mutatePage func(string) string) *httptest.Server {
	t.Helper()
	var gzbuf []byte
	{
		var b strings.Builder
		w := gzip.NewWriter(&b)
		if _, err := w.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		gzbuf = []byte(b.String())
	}
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		page := fmt.Sprintf(`<dl>
<dd>CSV</dd><dt>MD5SUM</dt><dd class="small">aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa</dd>
<dt>SHA1SUM</dt><dd class="small">bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb</dd>
<a href='https://download.db-ip.com/free/dbip-country-lite-2026-11.csv.gz'>csv</a>
<dd>MMDB</dd><dt>Release</dt><dd>November 2026</dd>
<dt>MD5SUM</dt><dd class="small">%s</dd>
<dt>SHA1SUM</dt><dd class="small">%s</dd>
<a href='https://download.db-ip.com/free/dbip-country-lite-2026-11.mmdb.gz'>Download MMDB</a>
</dl>`, md, sha)
		if mutatePage != nil {
			page = mutatePage(page)
		}
		// Подменяем официальный URL на локальный сервер, парсер всё равно берёт download.db-ip.com;
		// сам файл скрипт качает по GEOIP_DOWNLOAD_URL.
		_, _ = w.Write([]byte(page))
	})
	mux.HandleFunc("/db.mmdb.gz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(gzbuf)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func runGeoipUpdate(t *testing.T, dir, db, status, textDir, envFile, pageURL, dlURL string, extra []string, adminBody string) (int, string) {
	t.Helper()
	admin := filepath.Join(dir, "bin/admin")
	if adminBody == "" {
		adminBody = "#!/bin/sh\necho type=DBIP-Country-Lite built=2026-11-01 dbip=true\necho 8.8.8.8 US\necho 77.88.8.8 RU\n"
	}
	write(t, admin, adminBody)
	restartLog := filepath.Join(dir, "restart.log")
	write(t, filepath.Join(dir, "bin/restart-goanime"), "#!/bin/sh\necho restarted >>"+restartLog+"\n")
	cmd := exec.Command("bash", filepath.Join(dir, "scripts/update-geoip.sh"))
	cmd.Env = append(os.Environ(), append([]string{
		"PATH=" + filepath.Join(dir, "bin") + ":" + os.Getenv("PATH"),
		"GEOIP_DIR=" + filepath.Dir(db),
		"GEOIP_DB=" + db,
		"GEOIP_NEW=" + filepath.Join(filepath.Dir(db), ".dbip-country-lite.mmdb.new"),
		"GEOIP_STATUS_FILE=" + status,
		"GEOIP_TEXTFILE_DIR=" + textDir,
		"ADMIN_BIN=" + admin,
		"ENV_FILE=" + envFile,
		"GEOIP_PAGE_URL=" + pageURL,
		"GEOIP_DOWNLOAD_URL=" + dlURL,
		"GEOIP_RESTART=" + filepath.Join(dir, "bin/restart-goanime"),
		"GEOIP_MIN_BYTES=4",
		"GEOIP_MAX_BYTES=40000000",
		"GEOIP_CHECK_IPS=8.8.8.8=US 77.88.8.8=RU",
	}, extra...)...)
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

func TestUpdateGeoipScript(t *testing.T) {
	payload := []byte("MMDB-TEST-PAYLOAD-OK")
	sha := fmt.Sprintf("%x", sha1.Sum(payload))
	md := fmt.Sprintf("%x", md5.Sum(payload))

	t.Run("success", func(t *testing.T) {
		dir, db, status, textDir, envFile := geoipFixture(t)
		if err := os.WriteFile(db, []byte("OLD"), 0o644); err != nil {
			t.Fatal(err)
		}
		srv := serveGeoip(t, payload, sha, md, nil)
		code, out := runGeoipUpdate(t, dir, db, status, textDir, envFile, srv.URL+"/page", srv.URL+"/db.mmdb.gz", nil, "")
		if code != 0 {
			t.Fatalf("успех: %d\n%s", code, out)
		}
		got, _ := os.ReadFile(db)
		if string(got) != string(payload) {
			t.Fatalf("база не заменена: %q", got)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(db), ".dbip-country-lite.mmdb.new")); !os.IsNotExist(err) {
			t.Fatal("временный файл остался")
		}
		st, _ := os.ReadFile(status)
		if !strings.Contains(string(st), "goanime_geoip_last_success_timestamp_seconds") || strings.Contains(string(st), "goanime_geoip_last_success_timestamp_seconds 0\n") {
			t.Fatalf("метрика успеха: %s", st)
		}
		if tf, _ := os.ReadFile(filepath.Join(textDir, "goanime_geoip.prom")); string(tf) != string(st) {
			t.Fatal("textfile не совпал с файлом состояния")
		}
		env, _ := os.ReadFile(envFile)
		if !strings.Contains(string(env), "APP_GEOIP_DB="+db) {
			t.Fatalf("в .env нет APP_GEOIP_DB: %s", env)
		}
		if log, _ := os.ReadFile(filepath.Join(dir, "restart.log")); !strings.Contains(string(log), "restarted") {
			t.Fatal("приложение не перезапускали")
		}
		if fi, _ := os.Stat(status); fi.Mode().Perm() != 0o644 {
			t.Fatalf("права статуса %v", fi.Mode().Perm())
		}
	})

	t.Run("bad checksum keeps old", func(t *testing.T) {
		dir, db, status, textDir, envFile := geoipFixture(t)
		if err := os.WriteFile(db, []byte("OLD-KEEP"), 0o644); err != nil {
			t.Fatal(err)
		}
		srv := serveGeoip(t, payload, sha, md, func(s string) string {
			return strings.Replace(s, sha, "0000000000000000000000000000000000000000", 1)
		})
		code, out := runGeoipUpdate(t, dir, db, status, textDir, envFile, srv.URL+"/page", srv.URL+"/db.mmdb.gz", nil, "")
		if code == 0 || !strings.Contains(out, "ПРОВАЛЕН") {
			t.Fatalf("ждали провал суммы: %d\n%s", code, out)
		}
		got, _ := os.ReadFile(db)
		if string(got) != "OLD-KEEP" {
			t.Fatalf("старый файл изменён: %q", got)
		}
		st, _ := os.ReadFile(status)
		if !strings.Contains(string(st), "goanime_geoip_last_failure_timestamp_seconds") {
			t.Fatalf("нет метрики провала: %s", st)
		}
		if log, _ := os.ReadFile(filepath.Join(dir, "restart.log")); len(log) != 0 {
			t.Fatal("перезапуск после провала")
		}
	})

	t.Run("check fail keeps old", func(t *testing.T) {
		dir, db, status, textDir, envFile := geoipFixture(t)
		if err := os.WriteFile(db, []byte("OLD-KEEP"), 0o644); err != nil {
			t.Fatal(err)
		}
		srv := serveGeoip(t, payload, sha, md, nil)
		code, out := runGeoipUpdate(t, dir, db, status, textDir, envFile, srv.URL+"/page", srv.URL+"/db.mmdb.gz", nil,
			"#!/bin/sh\necho 'geoip-check: отказ' >&2; exit 1\n")
		if code == 0 || !strings.Contains(out, "ПРОВАЛЕН") {
			t.Fatalf("ждали провал проверки: %d\n%s", code, out)
		}
		got, _ := os.ReadFile(db)
		if string(got) != "OLD-KEEP" {
			t.Fatalf("старый файл изменён: %q", got)
		}
	})
}

// TestGeoipUnits — таймер 3-го числа в 05:15 Якутска, сервис вызывает scripts/update-geoip.sh.
func TestGeoipUnits(t *testing.T) {
	read := func(n string) string {
		b, err := os.ReadFile("../../deploy/server/" + n)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	tm, sv := read("goanime-geoip.timer"), read("goanime-geoip.service")
	for _, w := range []string{"OnCalendar=*-*-03 05:15:00 Asia/Yakutsk", "Persistent=true"} {
		if !strings.Contains(tm, w) {
			t.Errorf("таймер: нет %q", w)
		}
	}
	for _, w := range []string{
		"ExecStart=/bin/bash /opt/anime_go/scripts/update-geoip.sh",
		"GEOIP_DB=/opt/anime_go/geoip/dbip-country-lite.mmdb",
		"GEOIP_STATUS_FILE=/var/lib/goanime/geoip.prom",
		"GEOIP_TEXTFILE_DIR=/var/lib/node_exporter/textfile",
		"ReadWritePaths=/opt/anime_go/geoip",
	} {
		if !strings.Contains(sv, w) {
			t.Errorf("сервис: нет %q", w)
		}
	}
}

// TestDeployShipsUpdateGeoip — deploy.sh кладёт scripts/update-geoip.sh в релиз (иначе таймер на сервере не стартует).
func TestDeployShipsUpdateGeoip(t *testing.T) {
	b, err := os.ReadFile("../../deploy/server/deploy.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "scripts/update-geoip.sh") {
		t.Fatal("deploy.sh не копирует scripts/update-geoip.sh в релиз")
	}
}
