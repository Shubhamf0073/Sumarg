package seed

import "testing"

func TestLocalOnly(t *testing.T) {
	for url, ok := range map[string]bool{
		"postgres://u:p@localhost:5434/db?sslmode=disable":       true,
		"postgres://u:p@127.0.0.1:5434/db":                       true,
		"postgres://u:p@[::1]:5434/db":                           true,
		"postgres://u:p@/db?host=/tmp":                           true,
		"postgres://u:p@db.example.com/db":                       false,
		"postgres://u:p@localhost/db?host=prod.example.com":      false,
		"postgres://u:p@localhost/db?hostaddr=10.1.1.1":          false,
		"postgres://u:p@localhost:5434,prod.example.com:5432/db": false,
		"host=prod.example.com user=u dbname=db":                 false,
		"host=localhost user=u dbname=db":                        true,
		"::not a url::":                                          false,
	} {
		if err := LocalOnly(url); (err == nil) != ok {
			t.Errorf("%s: err %v, want ok %v", url, err, ok)
		}
	}
}
