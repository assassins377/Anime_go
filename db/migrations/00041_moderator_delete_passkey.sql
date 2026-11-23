-- L3: удаление тайтла и эпизода модератором подтверждается ключом доступа (аудит 2026-11-23, Н6;
-- docs/adr/0069-moderator-delete-passkey.md). Только расширение списков допустимых действий и целей.
-- +goose Up
ALTER TABLE admin_webauthn_action_challenges DROP CONSTRAINT admin_webauthn_action_challenges_purpose_check;
ALTER TABLE admin_webauthn_action_challenges ADD CONSTRAINT admin_webauthn_action_challenges_purpose_check
  CHECK (purpose IN (
    'staff.disable', 'staff.enable', 'viewer.disable', 'viewer.enable',
    'staff.grant_admin', 'staff.revoke_admin',
    'anime.delete', 'episode.delete'
  ));
ALTER TABLE admin_webauthn_action_challenges DROP CONSTRAINT admin_webauthn_action_challenges_target_type_check;
ALTER TABLE admin_webauthn_action_challenges ADD CONSTRAINT admin_webauthn_action_challenges_target_type_check
  CHECK (target_type IN ('admin_user', 'viewer_user', 'anime', 'episode'));

-- +goose Down
DELETE FROM admin_webauthn_action_challenges WHERE purpose IN ('anime.delete', 'episode.delete');
ALTER TABLE admin_webauthn_action_challenges DROP CONSTRAINT admin_webauthn_action_challenges_target_type_check;
ALTER TABLE admin_webauthn_action_challenges ADD CONSTRAINT admin_webauthn_action_challenges_target_type_check
  CHECK (target_type IN ('admin_user', 'viewer_user'));
ALTER TABLE admin_webauthn_action_challenges DROP CONSTRAINT admin_webauthn_action_challenges_purpose_check;
ALTER TABLE admin_webauthn_action_challenges ADD CONSTRAINT admin_webauthn_action_challenges_purpose_check
  CHECK (purpose IN (
    'staff.disable', 'staff.enable', 'viewer.disable', 'viewer.enable',
    'staff.grant_admin', 'staff.revoke_admin'
  ));
