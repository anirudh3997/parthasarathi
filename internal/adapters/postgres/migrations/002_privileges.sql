-- The app role must not touch migration history.
REVOKE ALL ON schema_migrations FROM parthasarathi_app;
-- The audit log is append-only for the app.
REVOKE UPDATE, DELETE ON audit_log FROM parthasarathi_app;
