-- Run with psql against the populated test database.
\set ON_ERROR_STOP on
ANALYZE trips;
-- Use the last row of the first batch as the continuation cursor.
SELECT stale_since AS cursor_time, id AS cursor_id
FROM (
    SELECT COALESCE(last_position_at, started_at) AS stale_since, id
    FROM trips WHERE status = 'active'
      AND COALESCE(last_position_at, started_at) < now() - make_interval(secs => 60)
    ORDER BY COALESCE(last_position_at, started_at), id LIMIT 100
) AS first_batch
ORDER BY stale_since DESC, id DESC LIMIT 1
\gset
EXPLAIN (ANALYZE, BUFFERS)
SELECT id, driver_id, COALESCE(last_position_at, started_at) AS stale_since
FROM trips
WHERE status = 'active'
  AND COALESCE(last_position_at, started_at) < now() - make_interval(secs => 60)
  AND (COALESCE(last_position_at, started_at), id) > (:'cursor_time'::timestamptz, :'cursor_id'::uuid)
ORDER BY COALESCE(last_position_at, started_at), id LIMIT 100;
