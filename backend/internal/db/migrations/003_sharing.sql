CREATE TABLE preferences (
    user_id       uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    home_city     text NOT NULL DEFAULT '',
    diet          text NOT NULL DEFAULT '',
    pace          text NOT NULL DEFAULT '' CHECK (pace IN ('','slow','medium','fast')),
    budget_style  text NOT NULL DEFAULT '' CHECK (budget_style IN ('','low','medium','high')),
    needs         text NOT NULL DEFAULT '',
    updated_at    timestamptz NOT NULL DEFAULT now()
);

-- A link shows one exact version until its owner points it at another one.
CREATE TABLE shares (
    trip_id     uuid PRIMARY KEY REFERENCES trips(id) ON DELETE CASCADE,
    plan_id     uuid NOT NULL REFERENCES plan_versions(id) ON DELETE CASCADE,
    token       text NOT NULL UNIQUE,
    created_at  timestamptz NOT NULL DEFAULT now()
);
