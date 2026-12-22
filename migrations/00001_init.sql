-- +goose Up
CREATE TABLE links (
  id             bigserial PRIMARY KEY,
  code           text NOT NULL UNIQUE,
  kind           text NOT NULL CHECK (kind IN ('url', 'bundle')),
  target_url     text,
  title          text NOT NULL DEFAULT '',
  password_hash  text,
  expires_at     timestamptz,
  max_downloads  integer CHECK (max_downloads > 0),
  download_count integer NOT NULL DEFAULT 0,
  disabled       boolean NOT NULL DEFAULT false,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  CHECK ((kind = 'url') = (target_url IS NOT NULL))
);

CREATE INDEX links_expires_at ON links (expires_at) WHERE expires_at IS NOT NULL;

CREATE TABLE files (
  id            uuid PRIMARY KEY,
  link_id       bigint NOT NULL REFERENCES links (id) ON DELETE CASCADE,
  object_key    text NOT NULL,
  thumb_key     text,
  name          text NOT NULL,
  size          bigint NOT NULL CHECK (size >= 0),
  content_type  text NOT NULL,
  width         integer,
  height        integer,
  position      integer NOT NULL DEFAULT 0,
  created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX files_link_id ON files (link_id, position);

CREATE TABLE clicks (
  id            bigserial PRIMARY KEY,
  link_id       bigint NOT NULL REFERENCES links (id) ON DELETE CASCADE,
  file_id       uuid,
  action        text NOT NULL CHECK (action IN ('view', 'redirect', 'download', 'zip')),
  at            timestamptz NOT NULL DEFAULT now(),
  country       text,
  browser       text,
  os            text,
  device        text,
  referer_host  text,
  visitor_hash  text
);

CREATE INDEX clicks_link_at ON clicks (link_id, at);
