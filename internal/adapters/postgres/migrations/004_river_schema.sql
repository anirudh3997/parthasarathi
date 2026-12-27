-- Migration 004: River job queue schema
CREATE SCHEMA IF NOT EXISTS river;
GRANT USAGE ON SCHEMA river TO parthasarathi_app;
GRANT CREATE ON SCHEMA river TO parthasarathi_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA river TO parthasarathi_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA river GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO parthasarathi_app;
