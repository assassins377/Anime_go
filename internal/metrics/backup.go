package metrics

import (
	"bufio"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// Состояние резервного копирования (L3 O4, ADR 0028). scripts/backup.sh после успешной копии атомарно
// пишет файл в формате textfile Prometheus (его же может читать textfile-коллектор node_exporter);
// приложение при scrape читает из него только известные числа (локальные и off-site) — сам файл наружу не пересылается.

// BackupMaxFile — предел чтения файла состояния.
const BackupMaxFile = 8192

// BackupStat — разобранное состояние; OK — файл прочитан и в нём есть время успешной копии.
type BackupStat struct {
	LastSuccess, LastFailure, SizeBytes              float64
	OffsiteSuccess, OffsiteFailure, OffsiteSizeBytes float64
	// Режим «только дозапись» (ADR 0089): число префиксов в S3 и время самого старого; 0 — не измерялось.
	OffsitePrefixes, OffsiteOldest float64
	OK                             bool
}

var backupNames = map[string]bool{
	"goanime_backup_last_success_timestamp_seconds":         true,
	"goanime_backup_last_failure_timestamp_seconds":         true,
	"goanime_backup_last_size_bytes":                        true,
	"goanime_backup_offsite_last_success_timestamp_seconds": true,
	"goanime_backup_offsite_last_failure_timestamp_seconds": true,
	"goanime_backup_offsite_last_size_bytes":                true,
	"goanime_backup_offsite_prefixes":                       true,
	"goanime_backup_offsite_oldest_timestamp_seconds":       true,
}

// ReadBackupStatus — разбор файла; ошибка чтения или формата — OK=false (значения не публикуются).
// Время успеха из будущего (больше now + 1 ч) — тоже OK=false: часы или файл неверны.
func ReadBackupStatus(path string, now time.Time) BackupStat {
	f, err := os.Open(path)
	if err != nil {
		return BackupStat{}
	}
	defer f.Close()
	var st BackupStat
	sc := bufio.NewScanner(io.LimitReader(f, BackupMaxFile))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fs := strings.Fields(line)
		if len(fs) != 2 || !backupNames[fs[0]] {
			return BackupStat{}
		}
		v, err := strconv.ParseFloat(fs[1], 64)
		if err != nil || v < 0 || math.IsInf(v, 0) || math.IsNaN(v) {
			return BackupStat{}
		}
		switch fs[0] {
		case "goanime_backup_last_success_timestamp_seconds":
			st.LastSuccess = v
		case "goanime_backup_last_failure_timestamp_seconds":
			st.LastFailure = v
		case "goanime_backup_last_size_bytes":
			st.SizeBytes = v
		case "goanime_backup_offsite_last_success_timestamp_seconds":
			st.OffsiteSuccess = v
		case "goanime_backup_offsite_last_failure_timestamp_seconds":
			st.OffsiteFailure = v
		case "goanime_backup_offsite_last_size_bytes":
			st.OffsiteSizeBytes = v
		case "goanime_backup_offsite_prefixes":
			st.OffsitePrefixes = v
		case "goanime_backup_offsite_oldest_timestamp_seconds":
			st.OffsiteOldest = v
		}
	}
	if sc.Err() != nil || st.LastSuccess <= 0 || st.LastSuccess > float64(now.Add(time.Hour).Unix()) {
		return BackupStat{}
	}
	st.OK = true
	return st
}

func (r *Registry) writeBackup(w io.Writer) {
	st := ReadBackupStatus(r.BackupFile, time.Now())
	up := 0.0
	if st.OK {
		up = 1
		gauge(w, "goanime_backup_last_success_timestamp_seconds", "Время последней успешной локальной резервной копии (unix, scripts/backup.sh).", st.LastSuccess)
		gauge(w, "goanime_backup_last_failure_timestamp_seconds", "Время последнего провала локальной копии scripts/backup.sh (unix; 0 — не было).", st.LastFailure)
		gauge(w, "goanime_backup_last_size_bytes", "Размер последней успешной локальной копии, байт.", st.SizeBytes)
		gauge(w, "goanime_backup_offsite_last_success_timestamp_seconds", "Время последней успешной выгрузки off-site (unix).", st.OffsiteSuccess)
		gauge(w, "goanime_backup_offsite_last_failure_timestamp_seconds", "Время последнего провала выгрузки off-site (unix; 0 — не было).", st.OffsiteFailure)
		gauge(w, "goanime_backup_offsite_last_size_bytes", "Размер последней успешной off-site копии (шифротекст), байт.", st.OffsiteSizeBytes)
		gauge(w, "goanime_backup_offsite_prefixes", "Число префиксов goanime/<UTC>/ в S3 (режим только дозапись, ADR 0089; 0 — не измерялось).", st.OffsitePrefixes)
		gauge(w, "goanime_backup_offsite_oldest_timestamp_seconds", "Время самого старого префикса в S3 (unix; 0 — не измерялось).", st.OffsiteOldest)
	}
	gauge(w, "goanime_backup_status_up", "1 — файл состояния бэкапа прочитан (APP_BACKUP_STATUS_FILE).", up)
}
