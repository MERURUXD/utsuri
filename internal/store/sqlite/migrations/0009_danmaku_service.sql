-- Each service numbers its comment libraries in its own way.
ALTER TABLE danmaku_links ADD COLUMN service TEXT NOT NULL DEFAULT 'dandanplay';
