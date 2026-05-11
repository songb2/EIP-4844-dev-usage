package main

import (
	"context"
	"crypto/ecdsa"
	crand "crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"strings"
	"time"

	"github.com/consensys/gnark-crypto/ecc/bls12-381/fr"
	gokzg4844 "github.com/crate-crypto/go-kzg-4844"
	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/crypto/kzg4844"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/ethclient/gethclient"
	"github.com/ethereum/go-ethereum/log"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/holiman/uint256"
	"github.com/joho/godotenv"
)

const escalateMultiplier = 1


func main() {
	glogger := log.NewGlogHandler(log.NewTerminalHandler(os.Stderr, true))
	glogger.Verbosity(log.LevelInfo)
	log.SetDefault(log.NewLogger(glogger))

	err := godotenv.Load(".env")
	if err != nil {
		log.Crit("failed to load .env file", "err", err)
	}

	privateKey, err := crypto.HexToECDSA(os.Getenv("PRIVATE_KEY"))
	if err != nil {
		log.Crit("failed to create private key", "err", err)
	}
	publicKey := privateKey.Public()
	publicKeyECDSA, ok := publicKey.(*ecdsa.PublicKey)
	if !ok {
		log.Crit("failed to cast public key to ECDSA")
	}
	fromAddress := crypto.PubkeyToAddress(*publicKeyECDSA)
	fmt.Println("from address: ", fromAddress.Hex())

	rpcClient, err := rpc.Dial(os.Getenv("RPC_PROVIDER_URL"))
	if err != nil {
		log.Crit("failed to connect to network", "err", err)
	}

	ethClient := ethclient.NewClient(rpcClient)
	gethClient := gethclient.New(rpcClient)

	chainID, err := ethClient.NetworkID(context.Background())
	if err != nil {
		log.Crit("failed to get network ID", "err", err)
	}

	// get starting nonce
	nonce, err := ethClient.PendingNonceAt(context.Background(), fromAddress)
	println("pending nonce:", nonce)

	if err != nil {
		log.Crit("failed to get pending nonce", "err", err)
	}

	gasTipCap, err := ethClient.SuggestGasTipCap(context.Background())
	gasTipCap = new(big.Int).Mul(gasTipCap, big.NewInt(escalateMultiplier))
	println("suggested gasTipCap:", gasTipCap.String())
	if err != nil {
		log.Crit("failed to get suggest gas tip cap", "err", err)
	}

	gasFeeCap, err := ethClient.SuggestGasPrice(context.Background())
	gasFeeCap = new(big.Int).Mul(gasFeeCap, big.NewInt(escalateMultiplier))
	println("suggested gasFeeCap:", gasFeeCap.String())
	if err != nil {
		log.Crit("failed to get suggest gas price", "err", err)
	}

	addr := strings.ToLower(fromAddress.Hex())

	var txpool map[string]map[string]map[string]interface{}
	if err := ethClient.Client().CallContext(context.Background(), &txpool, "txpool_content"); err == nil {
		// 把整个结构打印出来，便于调试
		data, _ := json.MarshalIndent(txpool, "", "  ")
		fmt.Println(string(data))

		if pending, ok := txpool["pending"][addr]; ok {
			for nonce, tx := range pending {
				fmt.Printf("pending tx nonce=%s tx=%v\n", nonce, tx)
			}
		} else {
			fmt.Println("本地址在 pending map 中不存在")
		}
	}

	var status struct{ Pending, Queued string }
	ethClient.Client().CallContext(context.Background(), &status, "txpool_status")
	fmt.Println("pool pending/queued:", status.Pending, status.Queued)


	latest, _ := ethClient.NonceAt(context.Background(), fromAddress, nil)          // 链上已确认 nonce
	pending, _ := ethClient.PendingNonceAt(context.Background(), fromAddress)      // 下一个可用 nonce
	count := pending - latest                                     // 也可以直接用 pendingCount(ctx,...)
	fmt.Printf("链上已确认 nonce=%d, pending nonce=%d, 计算的 pending count=%d\n", latest, pending, count)

	// // 如果检测到 pending count > 0，尝试发送一个替换交易覆盖最小 pending nonce（latest）
	// if count > 0 {
	// 	log.Info("检测到账户有 pending 交易，尝试发送替换交易覆盖最小 pending nonce", "latest", latest, "pending", pending, "count", count)

	// 	replacementNonce := latest
	// 	// 提高费用以提高被矿工接受的概率
	// 	factor := int64(escalateMultiplier * 5)
	// 	// newTip := new(big.Int).Mul(gasTipCap, big.NewInt(factor))
	// 	newFee := new(big.Int).Mul(gasFeeCap, big.NewInt(factor))

	// 	// 这里使用 LegacyTx（兼容性好）发送一个 0 ETH 的自发自收交易以覆盖卡住的 nonce
	// 	repTx := types.NewTx(&types.LegacyTx{
	// 		Nonce:    replacementNonce,
	// 		GasPrice: newFee,
	// 		Gas:      21000,
	// 		To:       &fromAddress,
	// 		Value:    big.NewInt(0),
	// 		Data:     nil,
	// 	})

	// 	authRep, aerr := bind.NewKeyedTransactorWithChainID(privateKey, chainID)
	// 	if aerr != nil {
	// 		log.Error("创建替换交易 transactor 失败", "err", aerr)
	// 	} else {
	// 		signedRep, sErr := authRep.Signer(authRep.From, repTx)
	// 		if sErr != nil {
	// 			log.Error("签名替换交易失败", "err", sErr)
	// 		} else {
	// 			if sendErr := ethClient.SendTransaction(context.Background(), signedRep); sendErr != nil {
	// 				log.Error("发送替换交易失败", "nonce", replacementNonce, "err", sendErr)
	// 			} else {
	// 				log.Info("替换交易已发送", "nonce", replacementNonce, "hash", signedRep.Hash().Hex())
	// 				// 等待短暂时间，让节点更新 pending 状态
	// 				time.Sleep(3 * time.Second)
	// 			}
	// 		}
	// 	}
	// }


	
	msg := ethereum.CallMsg{
		From:      fromAddress,
		To:        &fromAddress,
		GasFeeCap: gasFeeCap,
		GasTipCap: gasTipCap,
	}

	gasLimitWithoutAccessList, err := ethClient.EstimateGas(context.Background(), msg)
	println("gasLimitWithoutAccessList:", gasLimitWithoutAccessList)
	if err != nil {
		log.Crit("failed to estimate gas", "err", err)
	}

	// Explicitly set a gas limit to prevent the "insufficient funds for gas * price + value" error.
	// Because if msg.Gas remains unset, CreateAccessList defaults to using RPCGasCap(), which can be excessively high.
	msg.Gas = gasLimitWithoutAccessList * 3
	accessList, gasLimitWithAccessList, errStr, rpcErr := gethClient.CreateAccessList(context.Background(), msg)
	if rpcErr != nil {
		log.Crit("CreateAccessList RPC error", "error", rpcErr)
	}
	if errStr != "" {
		log.Crit("CreateAccessList reported error", "error", errStr)
	}

	// Fine-tune accessList because the 'to' address is automatically included in the access list by the Ethereum protocol: https://github.com/ethereum/go-ethereum/blob/v1.13.13/core/state/statedb.go#L1322
	// This function returns a recalculated gas estimation based on the adjusted access list.
	accessList, gasLimitWithAccessList = finetuneAccessList(accessList, gasLimitWithAccessList, msg.To)

	// Estimate pending block's blobFeeCap.
	parentHeader, err := ethClient.HeaderByNumber(context.Background(), nil)
	if err != nil {
		log.Crit("failed to get previous block header", "err", err)
	}
	// Use the ExcessBlobGas from parent header for pending block
	parentExcessBlobGas := *parentHeader.ExcessBlobGas
	// Calculate blob fee: fakeExponential(1, excessBlobGas) = 2^(excessBlobGas/131072)
	blobFeeCap := fakeExponential(1, parentExcessBlobGas)
	blobFeeCap = new(big.Int).Mul(blobFeeCap, big.NewInt(escalateMultiplier))

	log.Info("blob gas info", "excessBlobGas", parentExcessBlobGas, "blobFeeCap", blobFeeCap)

	// send 1000 transactions sequentially (按 nonce 顺序发送)
	const totalTx = 1000
	const poolLimit = uint64(16) // node's per-account pooled tx limit (adjust if needed)
	// var signedTx1, signedTx2 *types.Transaction
	signedTxs := make([]*types.Transaction, 0, totalTx)
	for i := 0; i < totalTx; i++ {
		// assign and advance nonce in order
		txNonce := latest
		latest++
		log.Info("preparing tx", "idx", i, "nonce", txNonce)

		// // wait until pending pool is below limit to avoid `account limit exceeded`
		// for {
		// 	pc, perr := pendingCount(context.Background(), ethClient, fromAddress)
		// 	if perr != nil {
		// 		log.Warn("failed to get pending count, will retry", "err", perr)
		// 		time.Sleep(1 * time.Second)
		// 		continue
		// 	}
		// 	if pc >= poolLimit {
		// 		log.Info("pending pool full, waiting", "pending", pc, "limit", poolLimit)
		// 		time.Sleep(1 * time.Second)
		// 		continue
		// 	}
		// 	break
		// }

		// create unique blob and sidecar per tx
		blob := randBlob()
		sideCar := makeSidecar([]kzg4844.Blob{blob})
		blobHashes := sideCar.BlobHashes()

		tx := &types.BlobTx{
			ChainID:    uint256.MustFromBig(chainID),
			Nonce:      txNonce,
			GasTipCap:  uint256.MustFromBig(gasTipCap),
			GasFeeCap:  uint256.MustFromBig(gasFeeCap),
			Gas:        gasLimitWithAccessList * 12 / 10,
			To:         fromAddress,
			BlobFeeCap: uint256.MustFromBig(blobFeeCap),
			BlobHashes: blobHashes,
			Sidecar:    sideCar,
		}

		if accessList != nil {
			tx.AccessList = *accessList
		}

		auth, err := bind.NewKeyedTransactorWithChainID(privateKey, chainID)
		if err != nil {
			log.Crit("failed to create transactor", "chainID", chainID, "err", err)
		}

		signedTx, err := auth.Signer(auth.From, types.NewTx(tx))
		if err != nil {
			log.Error("failed to sign tx", "idx", i, "nonce", txNonce, "err", err)
			continue
		}

		// try sending; if error occurs, log and attempt to refresh pending nonce and retry once
		err = ethClient.SendTransaction(context.Background(), signedTx)
		if err != nil {
			// Detect pool-limit errors vs nonce-gapped errors
			log.Error("failed to send tx", "idx", i, "nonce", txNonce, "err", err)

			// If error contains 'account limit exceeded' (pooled N txs), wait until pool drains then retry current tx
			if err.Error() == "account limit exceeded: pooled 16 txs" || contains(err.Error(), "account limit exceeded") {
				// wait until pending count drops below limit
				for {
					pc, perr := pendingCount(context.Background(), ethClient, fromAddress)
					log.Info("tx pool status during backoff", "pending", pc, "limit", poolLimit)
					if perr != nil {
						log.Warn("failed to get pending count during backoff", "err", perr)
						time.Sleep(1 * time.Second)
						continue
					}
					if pc >= poolLimit {
						log.Info("still full, sleeping before retry", "pending", pc)
						time.Sleep(2 * time.Second)
						continue
					}
					break
				}

				// retry signing & sending once
				auth2, aerr := bind.NewKeyedTransactorWithChainID(privateKey, chainID)
				if aerr != nil {
					log.Error("failed to create transactor for retry", "err", aerr)
					continue
				}
				signedTx2, serr := auth2.Signer(auth2.From, types.NewTx(tx))
				if serr != nil {
					log.Error("failed to sign tx for retry", "err", serr)
					continue
				}
				if sendErr := ethClient.SendTransaction(context.Background(), signedTx2); sendErr != nil {
					log.Error("retry send failed", "idx", i, "err", sendErr)
					continue
				}
				log.Info("sent tx on retry after pool drain", "idx", i, "nonce", tx.Nonce)
				time.Sleep(200 * time.Millisecond)
				continue
			}

			// For other errors (nonce too high), try to refresh pending nonce and resync
			refreshed, rerr := ethClient.PendingNonceAt(context.Background(), fromAddress)
			if rerr != nil {
				log.Error("failed to refresh pending nonce", "err", rerr)
				continue
			}
			if refreshed > txNonce {
				log.Warn("skipping tx due to refreshed nonce > txNonce", "idx", i, "txNonce", txNonce, "refreshed", refreshed)
				nonce = refreshed
				continue
			}

			// otherwise, attempt one retry with refreshed nonce
			tx.Nonce = refreshed
			auth2, aerr := bind.NewKeyedTransactorWithChainID(privateKey, chainID)
			if aerr != nil {
				log.Error("failed to create transactor for retry", "err", aerr)
				continue
			}
			signedTx2, serr := auth2.Signer(auth2.From, types.NewTx(tx))
			if serr != nil {
				log.Error("failed to sign tx for retry", "err", serr)
				continue
			}
			if sendErr := ethClient.SendTransaction(context.Background(), signedTx2); sendErr != nil {
				log.Error("retry send failed", "idx", i, "err", sendErr)
				nonce = refreshed + 1
				continue
			}
			log.Info("sent tx on retry", "idx", i, "nonce", refreshed)
			nonce = refreshed + 1
			time.Sleep(200 * time.Millisecond)
			continue
		}

		log.Info("sent tx", "idx", i, "hash", signedTx.Hash().Hex(), "nonce", signedTx.Nonce())
		// switch i {
		// 	case 0:
		// 		signedTx1 = signedTx
		// 	case 1:
		// 		signedTx2 = signedTx
		// }
		signedTxs = append(signedTxs, signedTx)
		// small pause so node updates pending nonce; adjust if you want more throughput
		// time.Sleep(50 * time.Millisecond)
	}
	
	// 开始轮询交易池状态
	pollTxPoolAndReceipts(ethClient, fromAddress.Hex(), signedTxs)

	log.Info("all transactions issued in order")
}

// 轮询 txpool 状态 + 查询最终上链状态
const pollInterval = 5 * time.Second
func pollTxPoolAndReceipts(client *ethclient.Client, fromAddr string, signedTxs []*types.Transaction) {
	fmt.Println("\n=== 开始轮询 txpool_content 和交易上链状态 ===")

	done := make([]bool, len(signedTxs))
	start := time.Now()

	for {
		var txpool map[string]map[string]map[string]interface{}
		err := client.Client().CallContext(context.Background(), &txpool, "txpool_content")
		if err != nil {
			fmt.Println("查询 txpool_content 失败:", err)
			time.Sleep(pollInterval)
			continue
		}

		pendingCount := len(txpool["pending"][fromAddr])
		queuedCount := len(txpool["queued"][fromAddr])

		fmt.Printf("[%s] Pending: %d, Queued: %d\n", time.Now().Format("15:04:05"), pendingCount, queuedCount)

		allDone := true
		for i, tx := range signedTxs {
			if done[i] {
				continue
			}
			receipt, err := client.TransactionReceipt(context.Background(), tx.Hash())
			if err == nil && receipt != nil {
				fmt.Printf("✅ Tx #%d 已上链！哈希: %s, 区块号: %d, 状态: %v\n",
					i, tx.Hash().Hex(), receipt.BlockNumber.Uint64(), receipt.Status)
				done[i] = true
			} else {
				allDone = false
			}
		}

		if allDone {
			fmt.Println("✅ 所有交易均已上链，结束轮询。")
			break
		}

		if time.Since(start) > 60*time.Minute {
			fmt.Println("⚠️ 超过60分钟仍未完成，可能交易被丢弃或余额不足。")
			break
		}

		time.Sleep(pollInterval)
	}
}

func makeSidecar(blobs []kzg4844.Blob) *types.BlobTxSidecar {
	var (
		commitments []kzg4844.Commitment
		proofs      []kzg4844.Proof
	)

	for _, blob := range blobs {
		c, _ := kzg4844.BlobToCommitment(&blob)
		p, _ := kzg4844.ComputeBlobProof(&blob, c)

		commitments = append(commitments, c)
		proofs = append(proofs, p)
	}

	return &types.BlobTxSidecar{
		Version:     types.BlobSidecarVersion0,  // <-- 显式设置 version 0
		Blobs:       blobs,
		Commitments: commitments,
		Proofs:      proofs,
	}
}

func randBlob() kzg4844.Blob {
	var blob kzg4844.Blob
	for i := 0; i < len(blob); i += gokzg4844.SerializedScalarSize {
		fieldElementBytes := randFieldElement()
		copy(blob[i:i+gokzg4844.SerializedScalarSize], fieldElementBytes[:])
	}
	return blob
}

func randFieldElement() [32]byte {
	bytes := make([]byte, 32)
	_, err := crand.Read(bytes)
	if err != nil {
		panic("failed to get random field element")
	}
	var r fr.Element
	r.SetBytes(bytes)

	return gokzg4844.SerializeScalar(r)
}

func finetuneAccessList(accessList *types.AccessList, gasLimitWithAccessList uint64, to *common.Address) (*types.AccessList, uint64) {
	if accessList == nil || to == nil {
		return accessList, gasLimitWithAccessList
	}

	var newAccessList types.AccessList
	for _, entry := range *accessList {
		if entry.Address == *to && len(entry.StorageKeys) <= 24 {
			// Based on: https://arxiv.org/pdf/2312.06574.pdf
			// We remove the address and respective storage keys as long as the number of storage keys <= 24.
			// This removal helps in preventing double-counting of the 'to' address in access list calculations.
			gasLimitWithAccessList -= 2400
			// Each storage key saves 100 gas units.
			gasLimitWithAccessList += uint64(100 * len(entry.StorageKeys))
		} else {
			// Otherwise, keep the entry in the new access list.
			newAccessList = append(newAccessList, entry)
		}
	}
	return &newAccessList, gasLimitWithAccessList
}

// pendingCount returns the number of pending transactions for an account as seen by the node.
func pendingCount(ctx context.Context, client *ethclient.Client, addr common.Address) (uint64, error) {
	// pendingNonce is the nonce for next pending tx
	pendingNonce, err := client.PendingNonceAt(ctx, addr)
	if err != nil {
		return 0, err
	}
	// latestNonce is the nonce for the latest mined tx
	latestNonce, err := client.NonceAt(ctx, addr, nil)
	if err != nil {
		return 0, err
	}
	if pendingNonce <= latestNonce {
		return 0, nil
	}
	return pendingNonce - latestNonce, nil
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

// fakeExponential implements the EIP-4844 blob fee calculation formula
// fee = 2^(excessBlobGas / 131072) in a truncated exponential manner
// When excessBlobGas is 0, returns factor (minimum blob fee)
func fakeExponential(factor uint64, denominator uint64) *big.Int {
	if denominator == 0 {
		return big.NewInt(int64(factor))
	}

	var (
		result    = big.NewInt(int64(factor))
		num       = big.NewInt(int64(factor))
		denom     = big.NewInt(int64(denominator))
		precision = uint64(10)
	)
	for i := uint64(1); i < precision; i++ {
		result.Add(result, new(big.Int).Div(new(big.Int).Mul(num, big.NewInt(int64(i))), denom))
		num.Mul(num, denom)
		num.Div(num, big.NewInt(int64(i+1)))
	}
	return result.Div(result, big.NewInt(int64(precision)))
}
