package blockchain

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
)

func TestCLICoreWalletAndTransactionFlow(t *testing.T) {
	t.Chdir(t.TempDir())
	originalTargetBits := targetBits
	targetBits = 8
	defer func() { targetBits = originalTargetBits }()

	cli := NewCLI()
	run := func(nodeID string, args ...string) error {
		originalArgs := os.Args
		originalNodeID, hadNodeID := os.LookupEnv("NODE_ID")
		fmt.Printf("\n$ simple-blockchain %s\n", strings.Join(args, " "))
		defer func() {
			os.Args = originalArgs
			if hadNodeID {
				_ = os.Setenv("NODE_ID", originalNodeID)
			} else {
				_ = os.Unsetenv("NODE_ID")
			}
		}()

		if err := os.Setenv("NODE_ID", nodeID); err != nil {
			return err
		}
		os.Args = append([]string{"simple-blockchain"}, args...)
		return cli.Run()
	}
	checkBalance := func(nodeID, address string, want int) {
		t.Helper()
		if err := run(nodeID, "getbalance", "-address", address); err != nil {
			t.Fatalf("getbalance for %s failed: %v", address, err)
		}
		if got := balanceFor(t, address, nodeID); got != want {
			t.Fatalf("balance for %s = %d, want %d", address, got, want)
		}
	}

	// Create the first wallet and use it as the genesis recipient.
	if err := run("3000", "createwallet"); err != nil {
		t.Fatalf("createwallet failed: %v", err)
	}
	owner := onlyAddress(t)
	if _, err := os.Stat(walletFile); err != nil {
		t.Fatalf("expected test wallet file: %v", err)
	}

	if err := run("3000", "createblockchain", "-address", owner); err != nil {
		t.Fatalf("createblockchain failed: %v", err)
	}
	if _, err := os.Stat(fmt.Sprintf(dbFile, "3000")); err != nil {
		t.Fatalf("expected test blockchain database: %v", err)
	}

	if got := balanceFor(t, owner, "3000"); got != subsidy {
		t.Fatalf("genesis balance = %d, want %d", got, subsidy)
	}
	checkBalance("3000", owner, subsidy)

	// Create a recipient and send part of the genesis reward.
	if err := run("3000", "createwallet"); err != nil {
		t.Fatalf("second createwallet failed: %v", err)
	}
	addresses := loadAddresses(t)
	if len(addresses) != 2 {
		t.Fatalf("wallet count = %d, want 2", len(addresses))
	}
	recipient := addresses[0]
	if recipient == owner {
		recipient = addresses[1]
	}

	if err := run("3000", "send", "-from", owner, "-to", recipient, "-amount", "3", "-mine"); err != nil {
		t.Fatalf("send failed: %v", err)
	}
	if got := balanceFor(t, owner, "3000"); got != subsidy-3+subsidy {
		t.Fatalf("owner balance after send = %d, want %d", got, subsidy-3+subsidy)
	}
	if got := balanceFor(t, recipient, "3000"); got != 3 {
		t.Fatalf("recipient balance after send = %d, want 3", got)
	}
	checkBalance("3000", owner, subsidy-3+subsidy)
	checkBalance("3000", recipient, 3)

	// The owner receives another mining reward when sending again.
	if err := run("3000", "send", "-from", owner, "-to", recipient, "-amount", "8", "-mine"); err != nil {
		t.Fatalf("second send failed: %v", err)
	}
	if got := balanceFor(t, owner, "3000"); got != subsidy-3+subsidy-8+subsidy {
		t.Fatalf("owner balance after second send = %d, want %d", got, subsidy-3+subsidy-8+subsidy)
	}
	if got := balanceFor(t, recipient, "3000"); got != 3+8 {
		t.Fatalf("recipient balance after second send = %d, want %d", got, 3+8)
	}
	checkBalance("3000", owner, subsidy-3+subsidy-8+subsidy)
	checkBalance("3000", recipient, 3+8)

	// The owner has 19 coins after the two transfers and rewards, so spending 20 must fail.
	err := run("3000", "send", "-from", owner, "-to", recipient, "-amount", "20", "-mine")
	if err == nil {
		t.Fatal("send succeeded with insufficient funds")
	}
	if !strings.Contains(err.Error(), "Not enough funds") {
		t.Fatalf("insufficient-funds error = %v, want it to contain Not enough funds", err)
	}
	if got := balanceFor(t, owner, "3000"); got != subsidy-3+subsidy-8+subsidy {
		t.Fatalf("owner balance changed after rejected send = %d, want %d", got, subsidy-3+subsidy-8+subsidy)
	}
}

func TestCLIMultiNodeMinerFlow(t *testing.T) {
	t.Chdir(t.TempDir())
	originalTargetBits := targetBits
	targetBits = 8
	defer func() { targetBits = originalTargetBits }()

	cli := NewCLI()
	addressNames := make(map[string]string)
	run := func(nodeID string, args ...string) error {
		t.Helper()
		originalArgs := os.Args
		originalNodeID, hadNodeID := os.LookupEnv("NODE_ID")
		command := strings.Join(args, " ")
		for address, name := range addressNames {
			command = strings.ReplaceAll(command, address, name)
		}
		fmt.Printf("\nNODE %s\n$ blockchain_go %s\n", nodeID, command)
		defer func() {
			os.Args = originalArgs
			if hadNodeID {
				_ = os.Setenv("NODE_ID", originalNodeID)
			} else {
				_ = os.Unsetenv("NODE_ID")
			}
		}()
		if err := os.Setenv("NODE_ID", nodeID); err != nil {
			return err
		}
		os.Args = append([]string{"simple-blockchain"}, args...)
		return cli.Run()
	}
	newWallet := func(nodeID string) string {
		t.Helper()
		before := make(map[string]struct{})
		for _, address := range loadAddresses(t) {
			before[address] = struct{}{}
		}
		if err := run(nodeID, "createwallet"); err != nil {
			t.Fatalf("createwallet on node %s failed: %v", nodeID, err)
		}
		for _, address := range loadAddresses(t) {
			if _, exists := before[address]; !exists {
				return address
			}
		}
		t.Fatal("createwallet did not add an address")
		return ""
	}
	checkBalance := func(nodeID, address string, want int) {
		t.Helper()
		if err := run(nodeID, "getbalance", "-address", address); err != nil {
			t.Fatalf("getbalance on node %s for %s failed: %v", nodeID, address, err)
		}
		if got := balanceFor(t, address, nodeID); got != want {
			t.Fatalf("node %s balance for %s = %d, want %d", nodeID, address, got, want)
		}
	}
	copyDatabase := func(fromNode, toNode string) {
		t.Helper()
		fmt.Printf("\nNODE %s\n$ cp blockchain_%s.db blockchain_%s.db\n", fromNode, fromNode, toNode)
		data, err := os.ReadFile(fmt.Sprintf(dbFile, fromNode))
		if err != nil {
			t.Fatalf("read node %s database: %v", fromNode, err)
		}
		if err := os.WriteFile(fmt.Sprintf(dbFile, toNode), data, 0o600); err != nil {
			t.Fatalf("copy database from node %s to %s: %v", fromNode, toNode, err)
		}
	}

	// Node 3000 creates the chain and its genesis recipient.
	central := newWallet("3000")
	addressNames[central] = "CENTRAL_NODE"
	wallet1 := newWallet("3001")
	addressNames[wallet1] = "WALLET_1"
	wallet2 := newWallet("3001")
	addressNames[wallet2] = "WALLET_2"
	wallet3 := newWallet("3001")
	addressNames[wallet3] = "WALLET_3"
	wallet4 := newWallet("3001")
	addressNames[wallet4] = "WALLET_4"
	miner := newWallet("3002")
	addressNames[miner] = "MINER_WALLET"
	fmt.Printf("\nWallet roles:\n  NODE 3000: CENTRAL_NODE = %s\n  NODE 3001: WALLET_1 = %s, WALLET_2 = %s, WALLET_3 = %s, WALLET_4 = %s\n  NODE 3002: MINER_WALLET = %s\n", central, wallet1, wallet2, wallet3, wallet4, miner)
	if err := run("3000", "createblockchain", "-address", central); err != nil {
		t.Fatalf("create blockchain on node 3000 failed: %v", err)
	}

	// Nodes 3001 and 3002 start from the same genesis database.
	fmt.Println("\nNODE 3000\n$ cp blockchain_3000.db blockchain_genesis.db")
	data, err := os.ReadFile(fmt.Sprintf(dbFile, "3000"))
	if err != nil {
		t.Fatalf("read central node database for genesis copy: %v", err)
	}
	if err := os.WriteFile("blockchain_genesis.db", data, 0o600); err != nil {
		t.Fatalf("save genesis database: %v", err)
	}
	fmt.Println("\nNODE 3001\n$ cp blockchain_genesis.db blockchain_3001.db")
	if err := os.WriteFile(fmt.Sprintf(dbFile, "3001"), data, 0o600); err != nil {
		t.Fatalf("initialize wallet node from genesis database: %v", err)
	}
	fmt.Println("\nNODE 3002\n$ cp blockchain_genesis.db blockchain_3002.db")
	if err := os.WriteFile(fmt.Sprintf(dbFile, "3002"), data, 0o600); err != nil {
		t.Fatalf("initialize miner node from genesis database: %v", err)
	}

	// The central node funds two wallets, mining each transfer immediately.
	for _, recipient := range []string{wallet1, wallet2} {
		if err := run("3000", "send", "-from", central, "-to", recipient, "-amount", "10", "-mine"); err != nil {
			t.Fatalf("funding %s from node 3000 failed: %v", recipient, err)
		}
	}

	// Model nodes 3001 and 3002 downloading the central node's two new blocks.
	copyDatabase("3000", "3001")
	copyDatabase("3000", "3002")
	checkBalance("3001", wallet1, 10)
	checkBalance("3001", wallet2, 10)
	checkBalance("3001", central, 10)

	// Node 3001 creates two unmined spends; node 3002 mines both and a reward.
	walletChain, err := OpenBlockchain("3001")
	if err != nil {
		t.Fatalf("open wallet node chain: %v", err)
	}
	utxoSet := UTXOSet{Blockchain: walletChain}
	tx1, err := NewUTXOTransaction(wallet1, wallet3, 1, &utxoSet)
	if err != nil {
		t.Fatalf("create wallet 1 transaction: %v", err)
	}
	tx2, err := NewUTXOTransaction(wallet2, wallet4, 1, &utxoSet)
	if err != nil {
		_ = walletChain.Close()
		t.Fatalf("create wallet 2 transaction: %v", err)
	}
	if err := walletChain.Close(); err != nil {
		t.Fatalf("close wallet node chain: %v", err)
	}

	minerChain, err := OpenBlockchain("3002")
	if err != nil {
		t.Fatalf("open miner node chain: %v", err)
	}
	coinbase, err := NewCoinbaseTX(miner, "")
	if err != nil {
		_ = minerChain.Close()
		t.Fatalf("create miner reward: %v", err)
	}
	minedBlock, err := minerChain.MineBlock([]*Transaction{tx1, tx2, coinbase})
	if err != nil {
		_ = minerChain.Close()
		t.Fatalf("mine pending transactions on node 3002: %v", err)
	}
	if err := (UTXOSet{Blockchain: minerChain}).Update(minedBlock); err != nil {
		_ = minerChain.Close()
		t.Fatalf("update miner UTXO set: %v", err)
	}
	if err := minerChain.Close(); err != nil {
		t.Fatalf("close miner node chain: %v", err)
	}

	// Deliver the mined block to node 3001 and apply its UTXO changes.
	walletChain, err = OpenBlockchain("3001")
	if err != nil {
		t.Fatalf("reopen wallet node chain: %v", err)
	}
	if err := walletChain.AddBlock(minedBlock); err != nil {
		_ = walletChain.Close()
		t.Fatalf("add miner block to node 3001: %v", err)
	}
	if err := (UTXOSet{Blockchain: walletChain}).Update(minedBlock); err != nil {
		_ = walletChain.Close()
		t.Fatalf("update wallet node UTXO set: %v", err)
	}
	if err := walletChain.Close(); err != nil {
		t.Fatalf("close updated wallet node chain: %v", err)
	}

	checkBalance("3001", wallet1, 9)
	checkBalance("3001", wallet2, 9)
	checkBalance("3001", wallet3, 1)
	checkBalance("3001", wallet4, 1)
	checkBalance("3001", miner, subsidy)

	// An omitted -miner flag is valid, while an explicitly empty value is not.
	if err := run("3001", "startnode", "-miner", ""); err == nil || !strings.Contains(err.Error(), "miner address cannot be empty") {
		t.Fatalf("startnode with an explicitly empty -miner value returned %v, want empty-address error", err)
	}

	// Run startnode through the CLI with a listener stub that stops immediately
	// after startup. This exercises both optional-miner forms without opening a
	// real socket or leaving a server running after the test.
	originalListen := listen
	listen = func(_, _ string) (net.Listener, error) { return testListener{}, nil }
	defer func() { listen = originalListen }()
	for _, args := range [][]string{{"startnode"}, {"startnode", "-miner", miner}} {
		err := run("3000", args...)
		if err == nil || !strings.Contains(err.Error(), "test listener stopped") {
			t.Fatalf("run %v returned %v, want startnode to reach the listener accept loop", args, err)
		}
	}
}

var errTestListenerStopped = errors.New("test listener stopped")

type testListener struct{}

func (testListener) Accept() (net.Conn, error) { return nil, errTestListenerStopped }
func (testListener) Close() error              { return nil }
func (testListener) Addr() net.Addr            { return testListenerAddr("test") }

type testListenerAddr string

func (testListenerAddr) Network() string  { return "test" }
func (a testListenerAddr) String() string { return string(a) }

func onlyAddress(t *testing.T) string {
	t.Helper()
	addresses := loadAddresses(t)
	if len(addresses) != 1 {
		t.Fatalf("wallet count = %d, want 1", len(addresses))
	}
	return addresses[0]
}

func loadAddresses(t *testing.T) []string {
	t.Helper()
	wallets, err := NewWallets()
	if err != nil {
		t.Fatalf("load wallets: %v", err)
	}
	return wallets.GetAddresses()
}

func balanceFor(t *testing.T, address, nodeID string) int {
	t.Helper()
	bc, err := OpenBlockchain(nodeID)
	if err != nil {
		t.Fatalf("open blockchain: %v", err)
	}
	defer func() {
		if err := bc.Close(); err != nil {
			t.Errorf("close blockchain: %v", err)
		}
	}()

	pubKeyHash, err := PubKeyHashFromAddress(address)
	if err != nil {
		t.Fatalf("decode address: %v", err)
	}
	utxoSet := UTXOSet{Blockchain: bc}
	utxos, err := utxoSet.FindUTXO(pubKeyHash)
	if err != nil {
		t.Fatalf("find UTXOs: %v", err)
	}

	balance := 0
	for _, utxo := range utxos {
		balance += utxo.Value
	}
	return balance
}
