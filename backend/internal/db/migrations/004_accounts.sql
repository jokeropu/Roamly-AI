-- A person can sign in with Google, with a password, or with both. "subject" stays as the account's first identity.
ALTER TABLE users ADD COLUMN google_id text UNIQUE;
ALTER TABLE users ADD COLUMN password_hash text;
ALTER TABLE users ADD COLUMN email_confirmed_at timestamptz;
UPDATE users SET google_id = subject WHERE subject LIKE 'google:%';
UPDATE users SET email_confirmed_at = created_at;
-- An email can belong to one account with a password.
CREATE UNIQUE INDEX users_password_email_idx ON users (lower(email)) WHERE password_hash IS NOT NULL;

ALTER TABLE sessions ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();

-- Links sent by email. Only a hash of each one is stored.
CREATE TABLE email_links (
    token_hash  bytea PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    purpose     text NOT NULL CHECK (purpose IN ('confirm','reset')),
    expires_at  timestamptz NOT NULL
);
CREATE INDEX email_links_user_idx ON email_links (user_id);

-- Counts sign-in attempts and emails, to slow down guessing. Keys are hashes, so no address is stored here.
CREATE TABLE attempts (
    key         bytea NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX attempts_key_idx ON attempts (key, created_at);
CREATE INDEX attempts_created_idx ON attempts (created_at);
