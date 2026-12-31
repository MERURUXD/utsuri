ALTER TABLE asset_prefs ADD COLUMN subtitle_index INTEGER NOT NULL DEFAULT 0 CHECK (subtitle_index >= 0);
