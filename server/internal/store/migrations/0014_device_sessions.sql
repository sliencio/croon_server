CREATE TABLE device_sessions (
    token_hash BLOB PRIMARY KEY NOT NULL,
    member_id INTEGER NOT NULL REFERENCES members(id) ON DELETE CASCADE
);
CREATE INDEX device_sessions_member ON device_sessions(member_id);

CREATE TRIGGER revoke_device_sessions_on_password_change
AFTER UPDATE OF secret_hash ON members
WHEN OLD.secret_hash <> NEW.secret_hash
BEGIN
    DELETE FROM device_sessions WHERE member_id = NEW.id;
END;
