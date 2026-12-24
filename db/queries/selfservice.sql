-- Самостоятельная выгрузка данных и удаление аккаунта зрителем (ADR 0087).

-- Выгрузка «мои данные» одним запросом (один снимок). Только перечисленные колонки (allowlist):
-- без хеша пароля, хешей токенов (сессии, ссылки, отписка), id персонала, заметок персонала и
-- чужих данных. Каждый список — не больше lim строк (самые новые); счётчики total — сколько всего.
-- Время — в часовом поясе сессии (приложение ставит UTC).
-- name: ExportViewerData :one
SELECT
  jsonb_build_object(
    'profile', (SELECT jsonb_build_object(
        'email', u.email,
        'nickname', u.nickname,
        'locale', u.locale,
        'created_at', u.created_at,
        'email_confirmed_at', u.email_confirmed_at,
        'password_changed_at', u.password_changed_at,
        'password_set', u.password_set,
        'last_active_at', u.last_active_at,
        'inactive_warning_sent_at', u.inactive_warned_at,
        'public_profile', jsonb_build_object(
          'code', u.public_id, 'public', u.profile_public, 'bio', u.bio,
          'has_avatar', u.avatar_key IS NOT NULL,
          'avatar_pending_since', u.avatar_pending_at,
          'avatar_rejected_at', u.avatar_rejected_at, 'avatar_reject_reason', u.avatar_reject_reason,
          'favorites_public', u.favorites_public, 'watchlist_public', u.watchlist_public),
        'settings', jsonb_build_object(
          'remember_progress', u.remember_progress,
          'show_continue_watching', u.show_continue_watching,
          'episode_notifications_opted_out_at', u.episode_notify_opt_out_at))
      FROM viewer_users u WHERE u.id = sqlc.arg(viewer_id)),
    'oauth_identities', coalesce((SELECT jsonb_agg(jsonb_build_object('provider', o.provider, 'subject', o.subject, 'email', o.email,
        'linked_at', o.created_at, 'last_login_at', o.last_login_at) ORDER BY o.provider)
      FROM viewer_oauth_identities o WHERE o.user_id = sqlc.arg(viewer_id)), '[]'::jsonb),
    'invite', (SELECT jsonb_agg(jsonb_build_object('created_at', i.created_at, 'used_at', i.used_at) ORDER BY i.id)
      FROM viewer_invites i WHERE i.user_id = sqlc.arg(viewer_id)),
    'active_sessions', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.id) FROM (
        SELECT s.id, s.device, s.created_at, s.last_seen_at, s.expires_at FROM viewer_sessions s
        WHERE s.user_id = sqlc.arg(viewer_id) AND s.revoked_at IS NULL AND s.expires_at > now()
        ORDER BY s.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'watch_history', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.updated_at DESC) FROM (
        SELECT a.slug AS anime, a.title, e.number AS episode, p.position_sec, p.duration_sec,
               p.updated_at, p.continue_hidden_at
        FROM viewer_watch_progress p JOIN episodes e ON e.id = p.episode_id JOIN anime a ON a.id = e.anime_id
        WHERE p.user_id = sqlc.arg(viewer_id) ORDER BY p.updated_at DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'favorites', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.added_at DESC) FROM (
        SELECT a.slug AS anime, a.title, f.created_at AS added_at
        FROM viewer_favorites f JOIN anime a ON a.id = f.anime_id
        WHERE f.viewer_id = sqlc.arg(viewer_id) ORDER BY f.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'watchlist', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.added_at DESC) FROM (
        SELECT a.slug AS anime, a.title, w.created_at AS added_at
        FROM viewer_watchlist w JOIN anime a ON a.id = w.anime_id
        WHERE w.viewer_id = sqlc.arg(viewer_id) ORDER BY w.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'follows', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.followed_at DESC) FROM (
        SELECT a.slug AS anime, a.title, f.created_at AS followed_at
        FROM anime_follows f JOIN anime a ON a.id = f.anime_id
        WHERE f.viewer_id = sqlc.arg(viewer_id) ORDER BY f.created_at DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'episode_notifications', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.created_at DESC) FROM (
        SELECT a.slug AS anime, e.number AS episode, j.state, j.created_at, j.sent_at
        FROM episode_notification_jobs j JOIN episodes e ON e.id = j.episode_id JOIN anime a ON a.id = e.anime_id
        WHERE j.viewer_id = sqlc.arg(viewer_id) ORDER BY j.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'in_app_notifications', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.created_at DESC) FROM (
        SELECT n.kind, a.slug AS anime, e.number AS episode, ar.slug AS article, n.read_at, n.created_at
        FROM viewer_notifications n LEFT JOIN anime a ON a.id = n.anime_id LEFT JOIN episodes e ON e.id = n.episode_id
        LEFT JOIN articles ar ON ar.id = n.article_id
        WHERE n.user_id = sqlc.arg(viewer_id) ORDER BY n.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'viewer_mutes', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.created_at DESC) FROM (
        SELECT m.muted_user_id,
               nullif(CASE WHEN v.profile_public AND NOT v.disabled THEN coalesce(v.public_id, '') ELSE '' END, '') AS code,
               m.created_at
        FROM viewer_mutes m JOIN viewer_users v ON v.id = m.muted_user_id
        WHERE m.user_id = sqlc.arg(viewer_id) ORDER BY m.created_at DESC, m.muted_user_id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'ratings', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.updated_at DESC) FROM (
        SELECT a.slug AS anime, a.title, r.score, r.created_at, r.updated_at
        FROM anime_ratings r JOIN anime a ON a.id = r.anime_id
        WHERE r.user_id = sqlc.arg(viewer_id) ORDER BY r.updated_at DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'article_likes', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.liked_at DESC) FROM (
        SELECT ar.slug AS article, ar.title, l.created_at AS liked_at
        FROM article_likes l JOIN articles ar ON ar.id = l.article_id
        WHERE l.user_id = sqlc.arg(viewer_id) ORDER BY l.created_at DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'article_bookmarks', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.added_at DESC) FROM (
        SELECT ar.slug AS article, ar.title, b.created_at AS added_at
        FROM article_bookmarks b JOIN articles ar ON ar.id = b.article_id
        WHERE b.user_id = sqlc.arg(viewer_id) ORDER BY b.created_at DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'episode_comments', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.id DESC) FROM (
        SELECT c.id, c.parent_id AS reply_to, a.slug AS anime, e.number AS episode, c.body,
               c.created_at, c.edited_at, c.deleted_at, c.hidden_at
        FROM episode_comments c JOIN episodes e ON e.id = c.episode_id JOIN anime a ON a.id = e.anime_id
        WHERE c.viewer_id = sqlc.arg(viewer_id) ORDER BY c.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'article_comments', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.id DESC) FROM (
        SELECT c.id, c.parent_id AS reply_to, ar.slug AS article, c.body,
               c.created_at, c.edited_at, c.deleted_at, c.hidden_at
        FROM article_comments c JOIN articles ar ON ar.id = c.article_id
        WHERE c.viewer_id = sqlc.arg(viewer_id) ORDER BY c.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'reports_filed', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.id DESC) FROM (
        SELECT r.id, r.target_kind, r.target_id, r.reason, r.details, r.status, r.created_at, r.handled_at
        FROM comment_reports r
        WHERE r.reporter_id = sqlc.arg(viewer_id) ORDER BY r.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'feedback', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.created_at DESC) FROM (
        SELECT m.ref, m.category, m.subject, m.body, m.reply_email, m.locale, m.state, m.created_at, m.updated_at,
               coalesce((SELECT jsonb_agg(jsonb_build_object('body', r.body, 'created_at', r.created_at) ORDER BY r.id)
                         FROM feedback_replies r WHERE r.feedback_id = m.id), '[]'::jsonb) AS replies
        FROM feedback_messages m
        WHERE m.viewer_id = sqlc.arg(viewer_id) ORDER BY m.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'sanctions', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.id DESC) FROM (
        SELECT s.id, s.kind, s.reason, s.starts_at, s.ends_at, s.revoked_at, s.revoke_reason, s.created_at
        FROM viewer_sanctions s
        WHERE s.viewer_id = sqlc.arg(viewer_id) ORDER BY s.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'appeals', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.id DESC) FROM (
        SELECT a.id, a.sanction_id, a.body, a.status, a.created_at, a.decided_at
        FROM sanction_appeals a
        WHERE a.viewer_id = sqlc.arg(viewer_id) ORDER BY a.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'inactivity_warnings', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.created_at DESC) FROM (
        SELECT w.state, w.created_at, w.sent_at
        FROM inactive_account_warnings w
        WHERE w.viewer_id = sqlc.arg(viewer_id) ORDER BY w.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'account_events', coalesce((SELECT jsonb_agg(to_jsonb(x) ORDER BY x.at DESC) FROM (
        SELECT l.action, l.at
        FROM admin_audit_log l
        WHERE l.object_type IN ('viewer', 'viewer_user') AND l.object_id = sqlc.arg(viewer_id)
        ORDER BY l.id DESC LIMIT sqlc.arg(lim)::int) x), '[]'::jsonb),
    'totals', jsonb_build_object(
      'watch_history', (SELECT count(*) FROM viewer_watch_progress p WHERE p.user_id = sqlc.arg(viewer_id)),
      'episode_comments', (SELECT count(*) FROM episode_comments c WHERE c.viewer_id = sqlc.arg(viewer_id)),
      'article_comments', (SELECT count(*) FROM article_comments c WHERE c.viewer_id = sqlc.arg(viewer_id)),
      'episode_notifications', (SELECT count(*) FROM episode_notification_jobs j WHERE j.viewer_id = sqlc.arg(viewer_id)),
      'in_app_notifications', (SELECT count(*) FROM viewer_notifications n WHERE n.user_id = sqlc.arg(viewer_id)),
      'viewer_mutes', (SELECT count(*) FROM viewer_mutes m WHERE m.user_id = sqlc.arg(viewer_id)),
      'account_events', (SELECT count(*) FROM admin_audit_log l
                         WHERE l.object_type IN ('viewer', 'viewer_user') AND l.object_id = sqlc.arg(viewer_id)))
  )::jsonb AS data,
  u.avatar_key, u.avatar_pending_key
FROM viewer_users u WHERE u.id = sqlc.arg(viewer_id);

-- Ключи файлов аватара перед удалением: файлы приложение удаляет сразу после коммита (запасной путь —
-- avatars-gc). Блокировка строки — до вызова функции удаления в той же транзакции.
-- name: GetViewerAvatarKeysForDelete :one
SELECT avatar_key, avatar_pending_key FROM viewer_users WHERE id = sqlc.arg(viewer_id) FOR UPDATE;

-- Самостоятельное удаление (00046): владелец — из действующей сессии; пароль проверен до вызова.
-- ok / no_session / disabled / sanctioned.
-- name: DeleteViewerSelf :one
SELECT viewer_delete_self(sqlc.arg(token_hash)::bytea)::text AS status;

-- Удаление по запросу (bin/admin viewer-delete, роль-мигратор): та же функция, что у остальных путей.
-- name: DeleteViewerAccounts :one
SELECT delete_viewer_accounts(sqlc.arg(ids)::bigint[])::bigint AS deleted;

-- Есть ли действующая санкция любого вида (страница подтверждения удаления).
-- name: HasAnyActiveViewerSanction :one
SELECT EXISTS (
  SELECT 1 FROM viewer_sanctions
  WHERE viewer_id = sqlc.arg(viewer_id) AND revoked_at IS NULL
    AND starts_at <= now() AND (ends_at IS NULL OR ends_at > now())
)::bool AS ok;
