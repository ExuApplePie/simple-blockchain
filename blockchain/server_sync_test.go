package blockchain

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

func TestHandleInventoryDownloadsBlocksOldestFirstAndUpdatesUTXO(t *testing.T) {
	t.Chdir(t.TempDir())
	originalTargetBits := targetBits
	targetBits = 8
	defer func() { targetBits = originalTargetBits }()

	owner, err := NewWallet()
	if err != nil {
		t.Fatal(err)
	}
	wallet1, err := NewWallet()
	if err != nil {
		t.Fatal(err)
	}
	wallet2, err := NewWallet()
	if err != nil {
		t.Fatal(err)
	}

	central, err := CreateBlockchain(owner.GetAddress(), "3000")
	if err != nil {
		t.Fatal(err)
	}
	if err := (UTXOSet{central}).Reindex(); err != nil {
		t.Fatal(err)
	}
	if err := central.Close(); err != nil {
		t.Fatal(err)
	}
	genesisDB, err := os.ReadFile("blockchain_3000.db")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("blockchain_3001.db", genesisDB, 0o600); err != nil {
		t.Fatal(err)
	}

	central, err = OpenBlockchain("3000")
	if err != nil {
		t.Fatal(err)
	}
	defer central.Close()
	for _, address := range []string{wallet1.GetAddress(), wallet2.GetAddress(), owner.GetAddress()} {
		coinbase, err := NewCoinbaseTX(address, "sync test")
		if err != nil {
			t.Fatal(err)
		}
		mined, err := central.MineBlock([]*Transaction{coinbase})
		if err != nil {
			t.Fatal(err)
		}
		if err := (UTXOSet{central}).Update(mined); err != nil {
			t.Fatal(err)
		}
	}
	centralHashes, err := central.GetBlockHashes()
	if err != nil {
		t.Fatal(err)
	}
	if len(centralHashes) != 4 {
		t.Fatalf("central chain has %d blocks, want genesis plus three", len(centralHashes))
	}
	blocks := make([]Block, 3)
	for i := range blocks {
		blocks[i], err = central.GetBlock(centralHashes[2-i])
		if err != nil {
			t.Fatal(err)
		}
	}

	follower, err := OpenBlockchain("3001")
	if err != nil {
		t.Fatal(err)
	}
	defer follower.Close()
	// Simulate a previous incomplete sync that stored the newest block without
	// its ancestors or corresponding UTXO updates.
	if err := follower.AddBlock(&blocks[2]); err != nil {
		t.Fatal(err)
	}

	originalNodeAddress, originalKnownNodes := nodeAddress, knownNodes
	originalTransit, originalSendData := blocksInTransit, sendData
	nodeAddress = "localhost:3001"
	knownNodes = []string{"localhost:3000"}
	blocksInTransit = nil
	defer func() {
		nodeAddress, knownNodes = originalNodeAddress, originalKnownNodes
		blocksInTransit, sendData = originalTransit, originalSendData
	}()

	var sent [][]byte
	sendData = func(_ string, request []byte) error {
		sent = append(sent, append([]byte(nil), request...))
		return nil
	}

	inventory := inv{AddrFrom: "localhost:3000", Type: "block", Items: centralHashes}
	if err := handleSyncInventory(t, inventory, follower); err != nil {
		t.Fatal(err)
	}
	assertRequestedBlock(t, sent, 0, blocks[0].Hash)

	if err := handleSyncBlock(t, blocks[0], follower); err != nil {
		t.Fatal(err)
	}
	assertRequestedBlock(t, sent, 1, blocks[1].Hash)
	if err := handleSyncBlock(t, blocks[1], follower); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 {
		t.Fatalf("sent %d getdata requests, want 2", len(sent))
	}

	height, err := follower.GetBestHeight()
	if err != nil {
		t.Fatal(err)
	}
	if height != 3 {
		t.Fatalf("follower height = %d, want 3", height)
	}
	for label, address := range map[string]string{"wallet 1": wallet1.GetAddress(), "wallet 2": wallet2.GetAddress()} {
		balance, err := syncTestBalance(follower, address)
		if err != nil {
			t.Fatal(err)
		}
		if balance != subsidy {
			t.Errorf("%s balance = %d, want %d", label, balance, subsidy)
		}
	}
}

func TestHandleGetBlocksRegistersRequestingPeer(t *testing.T) {
	t.Chdir(t.TempDir())
	originalTargetBits := targetBits
	targetBits = 8
	defer func() { targetBits = originalTargetBits }()

	owner, err := NewWallet()
	if err != nil {
		t.Fatal(err)
	}
	bc, err := CreateBlockchain(owner.GetAddress(), "3000")
	if err != nil {
		t.Fatal(err)
	}
	defer bc.Close()

	originalNodeAddress, originalKnownNodes, originalSendData := nodeAddress, knownNodes, sendData
	nodeAddress = "localhost:3000"
	knownNodes = []string{nodeAddress}
	defer func() {
		nodeAddress, knownNodes, sendData = originalNodeAddress, originalKnownNodes, originalSendData
	}()

	sendData = func(_ string, _ []byte) error { return nil }
	payload, err := json.Marshal(getblocks{AddrFrom: "localhost:3002"})
	if err != nil {
		t.Fatal(err)
	}
	request := append(commandToBytes("getblocks"), payload...)
	if err := handleGetBlocks(request, bc); err != nil {
		t.Fatal(err)
	}

	if !nodeIsKnown("localhost:3002") {
		t.Fatal("handleGetBlocks did not register the requesting peer")
	}
}

func handleSyncInventory(t *testing.T, payload inv, bc *Blockchain) error {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	request := append(commandToBytes("inv"), data...)
	return handleInv(request, bc)
}

func handleSyncBlock(t *testing.T, received Block, bc *Blockchain) error {
	t.Helper()
	data, err := received.Serialize()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(block{AddrFrom: "localhost:3000", Block: data})
	if err != nil {
		return err
	}
	request := append(commandToBytes("block"), payload...)
	return handleBlock(request, bc)
}

func assertRequestedBlock(t *testing.T, requests [][]byte, index int, hash []byte) {
	t.Helper()
	if len(requests) <= index {
		t.Fatalf("sent %d requests, want request %d", len(requests), index+1)
	}
	if got := bytesToCommand(requests[index][:commandLength]); got != "getdata" {
		t.Fatalf("request %d command = %q, want getdata", index+1, got)
	}
	var request getdata
	if err := json.Unmarshal(requests[index][commandLength:], &request); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(request.ID, hash) {
		t.Fatalf("request %d hash = %x, want %x", index+1, request.ID, hash)
	}
}

func syncTestBalance(bc *Blockchain, address string) (int, error) {
	pubKeyHash, err := PubKeyHashFromAddress(address)
	if err != nil {
		return 0, err
	}
	outputs, err := (UTXOSet{bc}).FindUTXO(pubKeyHash)
	if err != nil {
		return 0, err
	}
	balance := 0
	for _, output := range outputs {
		balance += output.Value
	}
	return balance, nil
}
