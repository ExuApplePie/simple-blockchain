package blockchain

import "testing"

// Spending one output of a transaction must not renumber its siblings, both
// after an incremental UTXO update and after a full reindex.
func TestSpendSiblingOutputAfterPartialSpend(t *testing.T) {
	for _, reindex := range []bool{false, true} {
		name := "update"
		if reindex {
			name = "reindex"
		}
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			originalTargetBits := targetBits
			targetBits = 8
			defer func() { targetBits = originalTargetBits }()

			wallets, err := NewWallets()
			if err != nil {
				t.Fatal(err)
			}
			alice, err := wallets.CreateWallet()
			if err != nil {
				t.Fatal(err)
			}
			bob, err := wallets.CreateWallet()
			if err != nil {
				t.Fatal(err)
			}
			if err := wallets.SaveToFile(); err != nil {
				t.Fatal(err)
			}

			bc, err := CreateBlockchain(alice, "test")
			if err != nil {
				t.Fatal(err)
			}
			defer bc.Close()
			utxos := UTXOSet{bc}
			if err := utxos.Reindex(); err != nil {
				t.Fatal(err)
			}

			mine := func(from, to string, amount int) {
				t.Helper()
				tx, err := NewUTXOTransaction(from, to, amount, &utxos)
				if err != nil {
					t.Fatalf("create transaction: %v", err)
				}
				block, err := bc.MineBlock([]*Transaction{tx})
				if err != nil {
					t.Fatalf("mine block: %v", err)
				}
				if reindex {
					err = utxos.Reindex()
				} else {
					err = utxos.Update(block)
				}
				if err != nil {
					t.Fatalf("refresh UTXO set: %v", err)
				}
			}

			// The first transfer creates output 0 (Bob) and output 1 (Alice's
			// change). Bob spends output 0, then Alice must still spend output 1.
			mine(alice, bob, 3)
			mine(bob, alice, 3)
			mine(alice, bob, 10)

			if got := balanceIn(t, utxos, bob); got != 10 {
				t.Fatalf("bob balance = %d, want 10", got)
			}
			if got := balanceIn(t, utxos, alice); got != 0 {
				t.Fatalf("alice balance = %d, want 0", got)
			}
		})
	}
}

func balanceIn(t *testing.T, utxos UTXOSet, address string) int {
	t.Helper()
	pubKeyHash, err := PubKeyHashFromAddress(address)
	if err != nil {
		t.Fatal(err)
	}
	outputs, err := utxos.FindUTXO(pubKeyHash)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, out := range outputs {
		total += out.Value
	}
	return total
}
