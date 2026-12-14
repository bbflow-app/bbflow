CREATE TABLE push_keys (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  private_key TEXT NOT NULL,
  public_key TEXT NOT NULL
) STRICT;

CREATE TABLE push_subscriptions (
  endpoint TEXT PRIMARY KEY,
  auth TEXT NOT NULL,
  p256dh TEXT NOT NULL,
  host TEXT NOT NULL,
  login TEXT NOT NULL
) STRICT;
