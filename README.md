# simple-blockchain

A small proof-of-work blockchain written in Go, with a command-line wallet and a basic peer-to-peer network. It is a learning project that shows how the core pieces of a Bitcoin-style system fit together.

> [!WARNING]
> This project is for education only. It is not secure and must not be used to hold anything of value. See [Known limitations](#known-limitations).

## Features

- **Proof-of-work mining** using SHA-256
- **UTXO transaction model** with change outputs and a persistent UTXO set
- **Signed transactions** using ECDSA on the P-256 curve
- **Merkle tree** hashing of the transactions in each block
- **Base58Check addresses** with a version byte and checksum
- **Persistent storage** with [bbolt](https://github.com/etcd-io/bbolt)
- **Multi-node networking** over TCP, with block sync and a mining node

## Getting started

### Prerequisites

- [Go](https://go.dev/dl/) 1.26 or later

### Build

```bash
git clone https://github.com/ExuApplePie/simple-blockchain.git
cd simple-blockchain
go build -o simple-blockchain .
```

### Quick start

Every command reads the `NODE_ID` environment variable, which selects the node's database file and is also its TCP port.

```bash
export NODE_ID=3000
```

Create two wallets. Each command prints a new address.

```bash
./simple-blockchain createwallet
```

```bash
./simple-blockchain createwallet
```

Create the chain, replacing `ALICE` with the first address. The genesis block pays that address 10 coins.

```bash
./simple-blockchain createblockchain -address ALICE
```

Send 3 coins to the second address and mine the block immediately.

```bash
./simple-blockchain send -from ALICE -to BOB -amount 3 -mine
```

Check the balance.

```bash
./simple-blockchain getbalance -address ALICE
```

The result is 17: the 10 coin genesis reward, minus 3 sent, plus a 10 coin mining reward. With `-mine`, the sender receives the reward.

## Commands

| Command | Description |
| --- | --- |
| `createwallet` | Generate a key pair, save it, and print its address |
| `listaddresses` | List the addresses in the wallet file |
| `createblockchain -address ADDRESS` | Create a chain and pay the genesis reward to `ADDRESS` |
| `getbalance -address ADDRESS` | Print the balance of `ADDRESS` |
| `send -from FROM -to TO -amount N [-mine]` | Send `N` coins. With `-mine`, mine the block locally; otherwise send the transaction to the central node |
| `printchain` | Print all blocks, newest first |
| `reindexutxo` | Rebuild the UTXO set from the chain |
| `startnode [-miner ADDRESS]` | Start a network node. With `-miner`, mine blocks and pay rewards to `ADDRESS` |

## Running a network

This example runs three nodes on one machine:

| `NODE_ID` | Role |
| --- | --- |
| `3000` | Central node, at the hardcoded address `localhost:3000` |
| `3001` | Miner |
| `3002` | Wallet used to submit transactions |

```mermaid
flowchart LR
    W[Wallet 3002] -- transaction --> C[Central node 3000]
    C -- relay --> M[Miner 3001]
    M -- new block --> C
```

Start from an empty directory state (no `blockchain_*.db` files). Create four addresses with `createwallet`: `ALICE`, `BOB`, `CAROL` and `MINER`.

**1. Prepare the chain.** Fund a second sender, then give every node the same copy of the chain.

```bash
NODE_ID=3000 ./simple-blockchain createblockchain -address ALICE
```

```bash
NODE_ID=3000 ./simple-blockchain send -from ALICE -to CAROL -amount 4 -mine
```

```bash
cp blockchain_3000.db blockchain_3001.db
cp blockchain_3000.db blockchain_3002.db
```

**2. Start the central node** in its own terminal.

```bash
NODE_ID=3000 ./simple-blockchain startnode
```

**3. Start the miner** in a second terminal.

```bash
NODE_ID=3001 ./simple-blockchain startnode -miner MINER
```

**4. Submit two transactions** from a third terminal. The miner starts mining once two transactions are waiting.

```bash
NODE_ID=3002 ./simple-blockchain send -from ALICE -to BOB -amount 1
```

```bash
NODE_ID=3002 ./simple-blockchain send -from CAROL -to BOB -amount 1
```

**5. Check the result.** Wait for the miner to print `New block is mined!`, stop both nodes with <kbd>Ctrl</kbd>+<kbd>C</kbd>, then run:

```bash
NODE_ID=3000 ./simple-blockchain getbalance -address BOB
```

The balance is 2.

> [!NOTE]
> A running node holds a lock on its database, so other commands using the same `NODE_ID` wait until it stops.

## How it works

1. **Transactions** spend earlier unspent outputs, create new ones, and return any excess to the sender as change. Each input is signed with the sender's private key.
2. **Blocks** commit to their transactions through a Merkle root and to their predecessor through its hash.
3. **Mining** searches for a nonce that gives a block hash with 20 leading zero bits.
4. **Storage** keeps blocks and the UTXO set in a separate bbolt database for each node.
5. **Networking** exchanges JSON messages over TCP (`version`, `getblocks`, `inv`, `getdata`, `block`, `tx`).

## Project structure

```text
.
├── main.go                      Entry point
└── blockchain/
    ├── cli*.go                  Command-line interface
    ├── block*.go                Blocks, chain, iteration and storage
    ├── proof_of_work.go         Mining and validation
    ├── merkle_tree.go           Transaction hashing
    ├── transaction*.go          Transactions, addresses and signing
    ├── utxo_set.go              Unspent output index
    ├── wallet*.go               Key pairs and wallet file
    └── server.go                Peer-to-peer node
```

## Data files

Both are created in the directory where you run the program.

| File | Contents |
| --- | --- |
| `wallets.dat` | Wallet keys, **unencrypted**, shared by all nodes run from that directory |
| `blockchain_<NODE_ID>.db` | Blocks and UTXO set for one node |

## Testing

```bash
go test ./...
```

## Known limitations

- **Some valid sends fail.** After one output of a transaction has been spent, spending a later output from the same transaction can fail with `Invalid Transaction`, because the UTXO set does not keep original output indexes. `reindexutxo` does not fix this.
- **Incomplete validation.** Verification does not check that inputs are still unspent or that output totals do not exceed input totals, so double spends are not rejected.
- **Untrusted peers are accepted.** Blocks received from other nodes are not validated, and network traffic is neither authenticated nor encrypted.
- **Malformed addresses** can crash `send` and `startnode -miner` instead of returning an error.
- **Fixed settings.** Mining difficulty, the 10 coin reward and the central node address are hardcoded. There are no transaction fees.
