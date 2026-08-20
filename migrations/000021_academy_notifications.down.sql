BEGIN;

DROP TRIGGER IF EXISTS notification_preferences_update_check ON academy.notification_preferences;
DROP FUNCTION IF EXISTS academy.enforce_notification_preference_update();
DROP TRIGGER IF EXISTS notifications_read_state_check ON academy.notifications;
DROP FUNCTION IF EXISTS academy.enforce_notification_read_state();
DROP TABLE academy.notification_preferences;
DROP TABLE academy.notifications;

COMMIT;
