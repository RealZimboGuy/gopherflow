-- Add a role to users; every existing user (including the seeded admin) becomes ADMIN.
ALTER TABLE users ADD COLUMN role VARCHAR(20) NOT NULL DEFAULT 'ADMIN';
