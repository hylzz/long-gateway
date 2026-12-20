package postgres

import "testing"

func TestMigrationHistoryValidation(t *testing.T) {
	expected := migrations()
	if err := verifyMigrations(nil, expected); err != nil {
		t.Fatal(err)
	}
	if err := verifyMigrations(expected, expected); err != nil {
		t.Fatal(err)
	}
	for _, applied := range [][]migration{
		{{name: expected[0].name, checksum: "modified"}},
		{{name: "unknown.sql", checksum: expected[0].checksum}},
		append(append([]migration{}, expected...), migration{name: "newer.sql"}),
	} {
		if err := verifyMigrations(applied, expected); err == nil {
			t.Fatal("invalid history accepted")
		}
	}
}
