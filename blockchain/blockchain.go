package blockchain

import (
	"errors"
	"fmt"
	"sync"

	bolt "go.etcd.io/bbolt"
)

const (
	dbFile              = "blockchain_%s.db"
	blocksBucket        = "blocks"
	lastHashKey         = "l"
	genesisCoinbaseData = "Exusiai loves apple pie"
)

// Blockchain stores the chain tip and the BoltDB handle used to persist blocks.
type Blockchain struct {
	tip []byte
	db  *bolt.DB
	mu  sync.Mutex
}

// Close releases the blockchain's database handle.
func (bc *Blockchain) Close() error {
	return bc.db.Close()
}

// MineBlock validates transactions, mines a block, and persists it as the new
// chain tip.
func (bc *Blockchain) MineBlock(transactions []*Transaction) (*Block, error) {
	bc.mu.Lock()
	defer bc.mu.Unlock()

	// Validate every transaction before mining so invalid data cannot become
	// part of the chain merely because it has a valid proof-of-work hash.
	for _, tx := range transactions {
		validTransaction, err := bc.VerifyTransaction(tx)
		if err != nil {
			return nil, fmt.Errorf("verify transaction: %w", err)
		}
		if validTransaction != true {
			return nil, errors.New("Invalid Transaction")
		}
	}

	var lastHeight int
	err := bc.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(blocksBucket))
		lastHash := b.Get([]byte(lastHashKey))
		blockData := b.Get(lastHash)
		block, err := DeserializeBlock(blockData)
		if err != nil {
			return err
		}
		lastHeight = block.Height
		return nil
	})
	newBlock, err := NewBlock(transactions, bc.tip, lastHeight+1)
	if err != nil {
		return nil, fmt.Errorf("mine new block: %w", err)
	}

	// Store the block and update the tip in one BoltDB write transaction.
	err = bc.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(blocksBucket))
		if b == nil {
			return errors.New("blocks bucket does not exist")
		}
		serializedData, err := newBlock.Serialize()
		if err != nil {
			return fmt.Errorf("serialize mined block: %w", err)
		}
		if err := b.Put(newBlock.Hash, serializedData); err != nil {
			return fmt.Errorf("store mined block: %w", err)
		}
		if err := b.Put([]byte(lastHashKey), newBlock.Hash); err != nil {
			return fmt.Errorf("update blockchain tip: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("persist mined block: %w", err)
	}
	bc.tip = newBlock.Hash

	return newBlock, nil
}

func (bc *Blockchain) GetBestHeight() (int, error) {
	var lastBlock Block

	err := bc.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(blocksBucket))
		lastHash := b.Get([]byte(lastHashKey))
		blockData := b.Get(lastHash)
		lastBlockPtr, err := DeserializeBlock(blockData)
		if err != nil {
			return err
		}
		lastBlock = *lastBlockPtr

		return nil
	})
	if err != nil {
		return -1, err
	}

	return lastBlock.Height, nil
}

func (bc *Blockchain) GetBlockHashes() ([][]byte, error) {
	var blocks [][]byte
	bci := bc.Iterator()

	for {
		block, err := bci.Next()
		if err != nil {
			return nil, err
		}
		blocks = append(blocks, block.Hash)

		if len(block.PrevBlockHash) == 0 {
			break
		}
	}

	return blocks, nil
}

func (bc *Blockchain) AddBlock(block *Block) error {
	err := bc.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(blocksBucket))
		blockInDb := b.Get(block.Hash)

		if blockInDb != nil {
			return nil
		}

		blockData, err := block.Serialize()
		if err != nil {
			return err
		}

		if err := b.Put(block.Hash, blockData); err != nil {
			return err
		}
		lastHash := b.Get([]byte(lastHashKey))
		lastBlockData := b.Get(lastHash)
		lastBlock, err := DeserializeBlock(lastBlockData)
		if err != nil {
			return err
		}

		if block.Height > lastBlock.Height {
			if err = b.Put([]byte(lastHashKey), block.Hash); err != nil {
				return err
			}
			bc.tip = block.Hash
		}
		return nil
	})
	return err
}

func (bc *Blockchain) GetBlock(blockHash []byte) (Block, error) {
	var block Block

	err := bc.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte(blocksBucket))

		blockData := b.Get(blockHash)
		if blockData == nil {
			return errors.New("Block not found.")
		}

		blockPointer, err := DeserializeBlock(blockData)
		if err != nil {
			return err
		}
		block = *blockPointer
		return nil
	})
	if err != nil {
		return block, err
	}

	return block, nil
}
