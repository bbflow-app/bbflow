package history

import (
	"database/sql"
	"errors"
)

// PushKeys returns the same VAPID identity across server starts and concurrent requests.
func (s *Store) PushKeys(generate func() (string, string, error)) (private, public string, err error) {
	read := func() error {
		return s.db.QueryRow("SELECT private_key,public_key FROM push_keys WHERE id=1").Scan(&private, &public)
	}
	if err = read(); !errors.Is(err, sql.ErrNoRows) {
		return
	}
	if private, public, err = generate(); err != nil {
		return
	}
	if _, err = s.db.Exec("INSERT INTO push_keys VALUES(1,?,?) ON CONFLICT(id) DO NOTHING", private, public); err != nil {
		return
	}
	err = read()
	return
}

// PushSubscription belongs to one browser installation. An empty login marks a local browser.
type PushSubscription struct {
	Endpoint, Auth, P256dh string
	Host, Login            string
}

func (s *Store) Subscribe(p PushSubscription) error {
	_, err := s.db.Exec(`INSERT INTO push_subscriptions VALUES(?,?,?,?,?)
 ON CONFLICT(endpoint) DO UPDATE SET auth=excluded.auth,p256dh=excluded.p256dh,host=excluded.host,login=excluded.login`, p.Endpoint, p.Auth, p.P256dh, p.Host, p.Login)
	return err
}

func (s *Store) Unsubscribe(endpoint string) error {
	_, err := s.db.Exec("DELETE FROM push_subscriptions WHERE endpoint=?", endpoint)
	return err
}

// PushSubscriptions skips remote devices when their host or login no longer has access.
// An empty endpoint selects all active subscriptions.
func (s *Store) PushSubscriptions(endpoint string) ([]PushSubscription, error) {
	rows, err := s.db.Query(`SELECT endpoint,auth,p256dh,host,login FROM push_subscriptions,settings
 WHERE (?='' OR endpoint=?) AND (login='' OR (remote_enabled AND host=remote_host AND login=remote_login COLLATE NOCASE))`, endpoint, endpoint)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []PushSubscription
	for rows.Next() {
		var p PushSubscription
		if err := rows.Scan(&p.Endpoint, &p.Auth, &p.P256dh, &p.Host, &p.Login); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}
