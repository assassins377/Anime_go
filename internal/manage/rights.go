package manage

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
)

// Права на материал (ADR 0015, docs/spec/content-rights.md). Запись на тайтл целиком или на эпизод;
// не правится и не удаляется: исправление — отзыв и новая запись. Каждое изменение — в журнал той же транзакцией.

// RightsBases, RightsStates — допустимые значения (совпадают с CHECK в 00016).
var (
	RightsBases     = []string{"own", "licensed"}
	RightsNewStates = []string{"pending", "approved"}
)

// RightsInput — поля формы записи прав (строки как пришли из формы).
type RightsInput struct {
	Episode     string // "" — весь тайтл, иначе номер эпизода
	Basis       string
	Holder      string
	ContractRef string
	Territories string // WW или коды ISO 3166-1 через запятую
	Uses        []string
	ValidFrom   string // YYYY-MM-DD
	ValidUntil  string // "" — бессрочно
	State       string // pending | approved
	Note        string
}

var (
	territoriesRe = regexp.MustCompile(`^(WW|[A-Z]{2}(,[A-Z]{2}){0,49})$`)
	rightsUses    = []string{"stream", "download", "promo"}
)

const dateLayout = "2006-01-02"

func parseDate(s string) (pgtype.Date, bool) {
	t, err := time.Parse(dateLayout, strings.TrimSpace(s))
	if err != nil || t.Year() < 1950 || t.Year() > 2200 {
		return pgtype.Date{}, false
	}
	return pgtype.Date{Time: t, Valid: true}, true
}

func (in_ RightsInput) validate() (db.AdminCreateRightsParams, int32, error) {
	bad := Invalid{}
	var p db.AdminCreateRightsParams
	var epNum int32
	if e := strings.TrimSpace(in_.Episode); e != "" {
		n, err := strconv.Atoi(e)
		if err != nil || n < 1 || n > 10000 {
			bad["episode"] = "Эпизод: номер от 1 до 10000 или пусто (весь тайтл)."
		}
		epNum = int32(n)
	}
	if !in(in_.Basis, RightsBases) {
		bad["basis"] = "Выберите основание."
	}
	p.Basis = in_.Basis
	var ok bool
	if p.Holder, ok = clean(in_.Holder, false); !ok || runes(p.Holder) < 1 || runes(p.Holder) > 256 {
		bad["holder"] = "Правообладатель или лицензиар: от 1 до 256 символов."
	}
	if p.ContractRef, ok = clean(in_.ContractRef, false); !ok || runes(p.ContractRef) < 1 || runes(p.ContractRef) > 256 {
		bad["contract_ref"] = "Документ: номер договора или место хранения, от 1 до 256 символов."
	}
	t := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(in_.Territories), " ", ""))
	if !territoriesRe.MatchString(t) {
		bad["territories"] = "Территории: WW (весь мир) или коды стран через запятую, например RU,KZ."
	}
	p.Territories = t
	var uses []string
	for _, u := range rightsUses { // порядок и состав — из allowlist, повторы отбрасываются
		for _, x := range in_.Uses {
			if x == u {
				uses = append(uses, u)
				break
			}
		}
	}
	if len(uses) == 0 || len(uses) != len(dedup(in_.Uses)) {
		bad["uses"] = "Отметьте хотя бы один способ использования."
	}
	p.Uses = strings.Join(uses, ",")
	if p.ValidFrom, ok = parseDate(in_.ValidFrom); !ok {
		bad["valid_from"] = "Дата начала: ГГГГ-ММ-ДД."
	}
	if strings.TrimSpace(in_.ValidUntil) != "" {
		if p.ValidUntil, ok = parseDate(in_.ValidUntil); !ok {
			bad["valid_until"] = "Дата окончания: ГГГГ-ММ-ДД или пусто (бессрочно)."
		} else if p.ValidFrom.Valid && p.ValidUntil.Time.Before(p.ValidFrom.Time) {
			bad["valid_until"] = "Окончание раньше начала."
		}
	}
	if !in(in_.State, RightsNewStates) {
		bad["state"] = "Выберите состояние."
	}
	p.State = in_.State
	if p.Note, ok = clean(in_.Note, true); !ok || runes(p.Note) > 1000 {
		bad["note"] = "Примечание: до 1000 символов."
	}
	if len(bad) > 0 {
		return p, 0, bad
	}
	return p, epNum, nil
}

func dedup(v []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range v {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// Rights — записи прав тайтла (новые сверху, до 200).
func (s Service) Rights(ctx context.Context, animeID int64) ([]db.AdminListRightsRow, error) {
	return db.New(s.DB).AdminListRights(ctx, animeID)
}

// CreateRights добавляет запись прав на тайтл или на его эпизод (по номеру).
func (s Service) CreateRights(ctx context.Context, a Actor, animeID int64, in_ RightsInput) (int64, error) {
	p, epNum, err := in_.validate()
	if err != nil {
		return 0, err
	}
	p.AnimeID = animeID
	p.CreatedBy = pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}
	var id int64
	err = s.tx(ctx, func(q *db.Queries) error {
		if _, err := q.AdminGetAnime(ctx, animeID); err != nil {
			return err
		}
		if epNum > 0 {
			eps, err := q.AdminListEpisodes(ctx, animeID)
			if err != nil {
				return err
			}
			for _, e := range eps {
				if e.Number == epNum {
					p.EpisodeID = pgtype.Int8{Int64: e.ID, Valid: true}
				}
			}
			if !p.EpisodeID.Valid {
				return Invalid{"episode": "У тайтла нет эпизода с таким номером."}
			}
		}
		if id, err = q.AdminCreateRights(ctx, p); err != nil {
			return err
		}
		det := map[string]any{"anime_id": animeID, "basis": p.Basis, "holder": p.Holder, "contract_ref": p.ContractRef,
			"territories": p.Territories, "uses": p.Uses, "valid_from": p.ValidFrom.Time.Format(dateLayout), "state": p.State}
		if p.EpisodeID.Valid {
			det["episode_id"] = p.EpisodeID.Int64
		}
		if p.ValidUntil.Valid {
			det["valid_until"] = p.ValidUntil.Time.Format(dateLayout)
		}
		return audit(ctx, q, a, "rights.create", "content_rights", id, det)
	})
	return id, err
}

// RightsTransition — допустимые смены состояния: подтвердить, отклонить, отозвать.
type RightsTransition string

const (
	RightsApprove RightsTransition = "approve" // pending → approved
	RightsReject  RightsTransition = "reject"  // pending → rejected
	RightsRevoke  RightsTransition = "revoke"  // approved → revoked (блокирует публикацию и просмотр сразу)
)

var rightsMoves = map[RightsTransition][2]string{
	RightsApprove: {"pending", "approved"},
	RightsReject:  {"pending", "rejected"},
	RightsRevoke:  {"approved", "revoked"},
}

// SetRightsState меняет состояние записи (reason обязателен для отзыва и отклонения). Возвращает id тайтла.
func (s Service) SetRightsState(ctx context.Context, a Actor, id int64, t RightsTransition, reason string) (int64, error) {
	mv, ok := rightsMoves[t]
	if !ok {
		return 0, ErrNotFound
	}
	r, okR := clean(reason, false)
	badReason := !okR || runes(r) > 500 || (t != RightsApprove && runes(r) < 3)
	var animeID int64
	err := s.tx(ctx, func(q *db.Queries) error {
		cur, err := q.AdminGetRights(ctx, id)
		if err != nil {
			return err
		}
		animeID = cur.AnimeID
		if badReason {
			return Invalid{"reason": "Причина: от 3 до 500 символов."}
		}
		n, err := q.AdminSetRightsState(ctx, db.AdminSetRightsStateParams{ID: id, State: mv[1], Reason: r, FromState: mv[0]})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		det := map[string]any{"anime_id": cur.AnimeID, "from": mv[0], "to": mv[1]}
		if r != "" {
			det["reason"] = r
		}
		if cur.EpisodeID.Valid {
			det["episode_id"] = cur.EpisodeID.Int64
		}
		return audit(ctx, q, a, "rights."+string(t), "content_rights", id, det)
	})
	return animeID, err
}
