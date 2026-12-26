package vault

import "testing"

func TestRejectInvalidAccount(t *testing.T) {
	for _, account := range []string{"", " \t\n", "fixture\x00suffix", "\xff"} {
		if validAccount(account) {
			t.Fatal("invalid account passed validation")
		}
		if value, err := Get(account); value != "" || err != errAccount {
			t.Error("Get did not reject invalid account")
		}
		if Put(account, "fixture") != errAccount {
			t.Error("Put did not reject invalid account")
		}
		if Delete(account) != errAccount {
			t.Error("Delete did not reject invalid account")
		}
	}
}
