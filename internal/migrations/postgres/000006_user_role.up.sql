-- Add a role to users; every existing user (including the seeded admin) becomes ADMIN.
ALTER TABLE users ADD COLUMN IF NOT EXISTS role VARCHAR(20) NOT NULL DEFAULT 'ADMIN';

-- The seeded admin was inserted with an explicit id, which leaves the users id sequence at 1, so the first
-- user created afterwards failed with a duplicate key. Move the sequence past the highest existing id.
-- It never moves backwards: GREATEST keeps the sequence's current value when it is already higher.
SELECT setval(pg_get_serial_sequence('users', 'id'),
              GREATEST((SELECT COALESCE(MAX(id), 1) FROM users), (SELECT last_value FROM users_id_seq)));
