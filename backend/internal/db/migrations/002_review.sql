ALTER TABLE trips DROP CONSTRAINT trips_status_check;
ALTER TABLE trips ADD CONSTRAINT trips_status_check
    CHECK (status IN ('planning','needs_input','draft','approved','refused','failed','cancelled'));
ALTER TABLE trips ADD COLUMN approved_version integer;

-- Set only for a run that changes an existing plan.
ALTER TABLE runs ADD COLUMN base_plan_id uuid REFERENCES plan_versions(id) ON DELETE CASCADE;
ALTER TABLE runs ADD COLUMN change text;
-- The trip goes back to this status if the change does not produce a new plan.
ALTER TABLE runs ADD COLUMN previous_status text;
CREATE INDEX runs_created_idx ON runs (created_at);

CREATE TABLE decisions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    plan_id     uuid NOT NULL REFERENCES plan_versions(id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    action      text NOT NULL CHECK (action IN ('approve','revise')),
    change      text,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX decisions_plan_idx ON decisions (plan_id, created_at);
