BEGIN;
INSERT INTO trips (id,user_id,driver_id,start_latitude,start_longitude,end_latitude,end_longitude,price,status,started_at,finished_at)
SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),0,0,0,0,100,
    CASE WHEN n <= 300 THEN 'active' ELSE 'completed' END,
    now() - interval '1 hour' - n * interval '1 second',
    CASE WHEN n > 300 THEN now() END
FROM generate_series(1,5000) AS n;
ANALYZE trips;

EXPLAIN (ANALYZE, BUFFERS)
SELECT id, driver_id, COALESCE(last_position_at, started_at)
FROM trips WHERE status = 'active'
 AND COALESCE(last_position_at, started_at) < now() - interval '60 seconds'
ORDER BY COALESCE(last_position_at, started_at), id;

EXPLAIN (ANALYZE, BUFFERS)
SELECT id, driver_id, COALESCE(last_position_at, started_at)
FROM trips WHERE status = 'active'
 AND COALESCE(last_position_at, started_at) < now() - interval '60 seconds'
 AND (COALESCE(last_position_at, started_at),id) >
     (now() - interval '64 minutes', '00000000-0000-0000-0000-000000000000'::uuid)
ORDER BY COALESCE(last_position_at, started_at), id LIMIT 100;
ROLLBACK;

