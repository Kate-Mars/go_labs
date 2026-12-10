-- +goose Up
DROP INDEX trips_stale_active_idx;
CREATE INDEX trips_stale_active_idx
    ON trips (COALESCE(last_position_at, started_at), id)
    WHERE status = 'active';

-- +goose Down
DROP INDEX trips_stale_active_idx;
CREATE INDEX trips_stale_active_idx
    ON trips (COALESCE(last_position_at, started_at))
    WHERE status = 'active';
