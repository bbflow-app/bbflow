-- Preserve the order of existing pins without changing their timestamps.
ALTER TABLE sessions ADD COLUMN pin_position INTEGER
    CHECK(pin_position IS NULL OR pinned_at IS NOT NULL);

WITH pins AS (
    SELECT id, row_number() OVER (ORDER BY pinned_at DESC, rowid DESC) - 1 AS position
    FROM sessions WHERE pinned_at IS NOT NULL
)
UPDATE sessions SET pin_position = pins.position FROM pins WHERE sessions.id = pins.id;
