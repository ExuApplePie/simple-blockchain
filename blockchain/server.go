package blockchain

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
)

const (
	protocol      = "tcp"
	nodeVersion   = 1
	commandLength = 12
)

type version struct {
	Version    int
	BestHeight int
	AddrFrom   string
}

type getblocks struct {
	AddrFrom string
}

type inv struct {
	AddrFrom string
	Type     string
	Items    [][]byte
}

type getdata struct {
	AddrFrom string
	Type     string
	ID       []byte
}

type block struct {
	AddrFrom string
	Block    []byte
}

type tx struct {
	AddrFrom    string
	Transaction []byte
}

type addr struct {
	AddrList []string
}

var nodeAddress string
var knownNodes = []string{"localhost:3000"}
var mempool = make(map[string]Transaction)
var blocksInTransit = [][]byte{}
var miningAddress string
var listen = net.Listen
var sendData = sendTCPData

func StartServer(nodeID, minerAddress string) error {
	nodeAddress = fmt.Sprintf("localhost:%s", nodeID)
	miningAddress = minerAddress
	ln, err := listen(protocol, nodeAddress)
	if err != nil {
		return fmt.Errorf("starting listener: %w", err)
	}
	defer func() {
		if closeErr := ln.Close(); closeErr != nil {
			if err == nil {
				err = closeErr
			} else {
				err = fmt.Errorf("%w (also failed to close listener: %v)", err, closeErr)
			}
		}
	}()

	bc, err := OpenBlockchain(nodeID)
	if err != nil {
		return fmt.Errorf("opening blockchain: %w", err)
	}
	defer bc.Close()

	// Noncentral nodes request the inventory on startup, even if their reported
	// height matches the central node. A previous interrupted sync may have
	// stored a later block while leaving gaps in the chain.
	if nodeAddress != knownNodes[0] {
		if err := sendGetBlocks(knownNodes[0]); err != nil {
			fmt.Printf("request blocks from central node: %v\n", err)
		}
	}
	for {
		conn, err := ln.Accept()
		if err != nil {
			return fmt.Errorf("accepting connection: %w", err)
		}
		go func() {
			if err := handleConnection(conn, bc); err != nil {
				fmt.Printf("handle peer connection: %v\n", err)
			}
		}()
	}
}

func requestBlocks() error {
	for _, node := range knownNodes {
		if err := sendGetBlocks(node); err != nil {
			return fmt.Errorf("send get blocks to node %s", node)
		}
	}
	return nil
}

func sendVersion(addr string, bc *Blockchain) error {
	bestHeight, err := bc.GetBestHeight()
	if err != nil {
		return err
	}
	payload, err := json.Marshal(version{nodeVersion, bestHeight, nodeAddress})
	if err != nil {
		return fmt.Errorf("Encoding payload: %w", err)
	}

	request := append(commandToBytes("version"), payload...)

	return sendData(addr, request)
}

func sendGetBlocks(address string) error {
	payload, err := json.Marshal(getblocks{nodeAddress})
	if err != nil {
		return err
	}

	request := append(commandToBytes("getblocks"), payload...)
	return sendData(address, request)
}

func sendGetData(address string, kind string, id []byte) error {
	payload, err := json.Marshal(getdata{nodeAddress, kind, id})
	if err != nil {
		return err
	}
	request := append(commandToBytes("getdata"), payload...)
	return sendData(address, request)
}

func sendTx(addr string, tnx *Transaction) error {
	serializedData, err := tnx.Serialize()
	if err != nil {
		return err
	}
	data := tx{nodeAddress, serializedData}
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}

	request := append(commandToBytes("tx"), payload...)
	return sendData(addr, request)
}

func sendInv(address, kind string, items [][]byte) error {
	inventory := inv{nodeAddress, kind, items}
	payload, err := json.Marshal(inventory)
	if err != nil {
		return err
	}

	request := append(commandToBytes("inv"), payload...)
	return sendData(address, request)
}

func sendBlock(address string, b *Block) error {
	serializedData, err := b.Serialize()
	if err != nil {
		return err
	}
	data := block{nodeAddress, serializedData}
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}

	request := append(commandToBytes("block"), payload...)
	return sendData(address, request)
}

func decodePayload(request []byte, payload any) error {
	return json.Unmarshal(request[commandLength:], payload)
}

func handleAddr(request []byte) error {
	var payload addr

	if err := decodePayload(request, &payload); err != nil {
		return err
	}

	knownNodes = append(knownNodes, payload.AddrList...)
	fmt.Printf("there are %d known nodes now!", len(knownNodes))
	return requestBlocks()
}

func handleGetBlocks(request []byte, bc *Blockchain) error {
	var payload getblocks

	if err := decodePayload(request, &payload); err != nil {
		return err
	}

	if !nodeIsKnown(payload.AddrFrom) {
		knownNodes = append(knownNodes, payload.AddrFrom)
	}

	blocks, err := bc.GetBlockHashes()
	if err != nil {
		return err
	}
	return sendInv(payload.AddrFrom, "block", blocks)
}

func handleVersion(request []byte, bc *Blockchain) error {
	var payload version

	if err := decodePayload(request, &payload); err != nil {
		return err
	}

	myBestHeight, err := bc.GetBestHeight()
	if err != nil {
		return err
	}
	foreignerBestHeight := payload.BestHeight

	var syncErr error
	if myBestHeight < foreignerBestHeight {
		syncErr = sendGetBlocks(payload.AddrFrom)
	} else if myBestHeight > foreignerBestHeight {
		syncErr = sendVersion(payload.AddrFrom, bc)
	}

	if !nodeIsKnown(payload.AddrFrom) {
		knownNodes = append(knownNodes, payload.AddrFrom)
	}
	return syncErr
}

func handleInv(request []byte, bc *Blockchain) error {
	var payload inv

	if err := decodePayload(request, &payload); err != nil {
		return err
	}

	fmt.Printf("Received inventory with %d %s\n", len(payload.Items), payload.Type)

	if payload.Type == "block" {
		// GetBlockHashes returns newest-to-oldest. Download missing blocks in
		// the opposite order so each block's parent is present before its UTXOs
		// are applied.
		blocksInTransit = nil
		for i := len(payload.Items) - 1; i >= 0; i-- {
			if _, err := bc.GetBlock(payload.Items[i]); err == nil {
				continue
			}
			blocksInTransit = append(blocksInTransit, payload.Items[i])
		}
		if len(blocksInTransit) == 0 {
			return (UTXOSet{bc}).Reindex()
		}
		blockHash := blocksInTransit[0]
		blocksInTransit = blocksInTransit[1:]
		return sendGetData(payload.AddrFrom, "block", blockHash)
	}

	if payload.Type == "tx" {
		if len(payload.Items) == 0 {
			return nil
		}
		txID := payload.Items[0]

		if mempool[hex.EncodeToString(txID)].ID == nil {
			return sendGetData(payload.AddrFrom, "tx", txID)
		}
	}

	return nil
}

func handleGetData(request []byte, bc *Blockchain) error {
	var payload getdata

	if err := decodePayload(request, &payload); err != nil {
		return err
	}

	if payload.Type == "block" {
		block, err := bc.GetBlock([]byte(payload.ID))
		if err != nil {
			return err
		}

		return sendBlock(payload.AddrFrom, &block)
	}

	if payload.Type == "tx" {
		txID := hex.EncodeToString(payload.ID)
		tx := mempool[txID]

		return sendTx(payload.AddrFrom, &tx)
	}

	return nil
}

func handleBlock(request []byte, bc *Blockchain) error {
	var payload block

	if err := decodePayload(request, &payload); err != nil {
		return err
	}

	blockData := payload.Block
	block, err := DeserializeBlock(blockData)

	if err != nil {
		return err
	}

	fmt.Println("Received a new block!")
	// should validate block before adding it to blockchain
	err = bc.AddBlock(block)
	if err != nil {
		return err
	}

	fmt.Printf("Added block %x\n", block.Hash)

	if len(blocksInTransit) > 0 {
		blockHash := blocksInTransit[0]
		blocksInTransit = blocksInTransit[1:]
		return sendGetData(payload.AddrFrom, "block", blockHash)
	}

	if err := (UTXOSet{bc}).Reindex(); err != nil {
		return fmt.Errorf("reindex UTXO set after block sync: %w", err)
	}
	return nil
}

func handleTx(request []byte, bc *Blockchain) error {
	var payload tx

	if err := decodePayload(request, &payload); err != nil {
		return err
	}

	txData := payload.Transaction
	var tx Transaction
	if err := DeserializeTransaction(txData, &tx); err != nil {
		return err
	}
	// must verify transactions before putting them in mempool
	mempool[hex.EncodeToString(tx.ID)] = tx

	if nodeAddress == knownNodes[0] {
		for _, node := range knownNodes {
			if node != nodeAddress && node != payload.AddrFrom {
				sendInv(node, "tx", [][]byte{tx.ID})
			}
		}
	} else {
		if len(mempool) >= 2 && len(miningAddress) > 0 {
			for len(mempool) > 0 {
				var txs []*Transaction

				for id := range mempool {
					tx := mempool[id]
					ok, err := bc.VerifyTransaction(&tx)
					if err != nil {
						return err
					}
					if ok {
						txs = append(txs, &tx)
					}
				}

				if len(txs) == 0 {
					fmt.Println("All transactions are invalid! Waiting for new ones...")
					return nil
				}

				cbTx, err := NewCoinbaseTX(miningAddress, "")
				if err != nil {
					return err
				}
				txs = append(txs, cbTx)

				newBlock, err := bc.MineBlock(txs)
				if err != nil {
					return err
				}
				UTXOSet := UTXOSet{bc}
				UTXOSet.Update(newBlock)

				fmt.Println("New block is mined!")

				for _, tx := range txs {
					txID := hex.EncodeToString(tx.ID)
					delete(mempool, txID)
				}

				for _, node := range knownNodes {
					if node != nodeAddress {
						sendInv(node, "block", [][]byte{newBlock.Hash})
					}
				}
			}
		}
	}
	return nil
}

func sendTCPData(addr string, data []byte) error {

	conn, err := net.Dial(protocol, addr)
	if err != nil {
		var updatedNodes []string

		for _, node := range knownNodes {
			if node != addr {
				updatedNodes = append(updatedNodes, node)
			}
		}
		knownNodes = updatedNodes
		return fmt.Errorf("%s is not available\n", addr)
	}

	defer conn.Close()

	_, err = io.Copy(conn, bytes.NewReader(data))
	return err
}

func commandToBytes(command string) []byte {
	var bytes [commandLength]byte

	for i, c := range command {
		bytes[i] = byte(c)
	}

	return bytes[:]
}

func bytesToCommand(bytes []byte) string {
	var command []byte
	for _, b := range bytes {
		if b != 0x0 {
			command = append(command, b)
		}
	}

	return fmt.Sprintf("%s", command)
}

func handleConnection(conn net.Conn, bc *Blockchain) error {
	request, err := io.ReadAll(conn)
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			if err == nil {
				err = closeErr
			} else {
				err = fmt.Errorf("%w (also failed to close listener: %v)", err, closeErr)
			}
		}
	}()
	if err != nil {
		return fmt.Errorf("reading request: %w", err)
	}
	command := bytesToCommand(request[:commandLength])
	fmt.Printf("Received %s command\n", command)

	switch command {
	case "addr":
		return handleAddr(request)
	case "block":
		return handleBlock(request, bc)
	case "inv":
		return handleInv(request, bc)
	case "getblocks":
		return handleGetBlocks(request, bc)
	case "getdata":
		return handleGetData(request, bc)
	case "tx":
		return handleTx(request, bc)
	case "version":
		return handleVersion(request, bc)
	default:
		fmt.Println("Unknown command")
	}

	return nil
}

func nodeIsKnown(addr string) bool {
	for _, node := range knownNodes {
		if node == addr {
			return true
		}
	}
	return false
}
