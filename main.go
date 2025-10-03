package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	bin "github.com/gagliardetto/binary"
	"github.com/gagliardetto/solana-go"
	associatedtokenaccount "github.com/gagliardetto/solana-go/programs/associated-token-account"
	"github.com/gagliardetto/solana-go/programs/system"
	"github.com/gagliardetto/solana-go/rpc"
	"github.com/joho/godotenv"
)

const (
	RPC_URL = "https://api.mainnet-beta.solana.com"

	JUPITER_QUOTE = "https://quote-api.jup.ag/v6/quote"
	JUPITER_SWAP  = "https://quote-api.jup.ag/v6/swap"

	WSOL_MINT = "So11111111111111111111111111111111111111112"  // Wrapped SOL
	USDC_MINT = "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v" // USDC
	USDT_MINT = "Es9vMFrzaCERmJfrF4H2FYD4KCoNkY11McCe8BenwNYB" // USDT
	BONK_MINT = "DezXAZ8z7PnrnRJjz3wXBoRgixCa6xjnB7YaB1pPB263" // BONK
	JUP_MINT  = "JUPyiwrYJFskUPiHa7hkeR8VUtAeFoSYbKedZNsDvCN"  // Jupiter
	SOL_MINT  = "11111111111111111111111111111111"             // Native SOL
	WBTC_MINT = "3NZ9JMVBmGAqocybic2c7LQCJScmgsAZ6vQqTDzcqmJh" // Wrapped Bitcoin
	ETH_MINT  = "7vfCXTUXx5WJV5JADk17DUJ4ksgau7utNKj4b963voxs"  // Wrapped Ethereum
)

// TokenInfo содержит информацию о токене
type TokenInfo struct {
	Mint     string
	Symbol   string
	Name     string
	Decimals int
}

// Доступные токены для свапа
var availableTokens = []TokenInfo{
	{USDC_MINT, "USDC", "USD Coin", 6},
	{USDT_MINT, "USDT", "Tether USD", 6},
	{BONK_MINT, "BONK", "Bonk", 5},
	{JUP_MINT, "JUP", "Jupiter", 6},
	{WBTC_MINT, "WBTC", "Wrapped Bitcoin", 8},
	{ETH_MINT, "ETH", "Wrapped Ethereum", 8},
}

// Текущий выбранный токен назначения (по умолчанию USDC)
var currentOutputToken = TokenInfo{USDC_MINT, "USDC", "USD Coin", 6}

type QuoteResponse struct {
	InputMint            string                   `json:"inputMint"`
	InAmount             string                   `json:"inAmount"`
	OutputMint           string                   `json:"outputMint"`
	OutAmount            string                   `json:"outAmount"`
	OtherAmountThreshold string                   `json:"otherAmountThreshold"`
	SwapMode             string                   `json:"swapMode"`
	SlippageBps          int                      `json:"slippageBps"`
	PriceImpactPct       string                   `json:"priceImpactPct"`
	RoutePlan            []map[string]interface{} `json:"routePlan"`
	ContextSlot          int64                    `json:"contextSlot"`
	TimeTaken            float64                  `json:"timeTaken"`
	MarketInfos          []MarketInfo             `json:"marketInfos"`
}

type MarketInfo struct {
	ID                 string  `json:"id"`
	Label              string  `json:"label"`
	InputMint          string  `json:"inputMint"`
	OutputMint         string  `json:"outputMint"`
	NotEnoughLiquidity bool    `json:"notEnoughLiquidity"`
	InPrice            float64 `json:"inPrice"`
	OutPrice           float64 `json:"outPrice"`
	PriceImpactPct     float64 `json:"priceImpactPct"`
	LpFee              LpFee   `json:"lpFee"`
	PlatformFee        LpFee   `json:"platformFee"`
}

type LpFee struct {
	Amount string  `json:"amount"`
	Mint   string  `json:"mint"`
	Pct    float64 `json:"pct"`
}

type PriorityFeeConfig struct {
	PriorityLevelWithMaxLamports *PriorityLevel `json:"priorityLevelWithMaxLamports,omitempty"`
	AutoMultiplier               *float64       `json:"autoMultiplier,omitempty"`
	JitoTipLamports              *int64         `json:"jitoTipLamports,omitempty"`
}

type PriorityLevel struct {
	MaxLamports   int64  `json:"maxLamports"`
	PriorityLevel string `json:"priorityLevel"` // "veryHigh", "high", "medium", "low"
}

type SwapRequest struct {
	QuoteResponse             QuoteResponse    `json:"quoteResponse"`
	UserPublicKey             string           `json:"userPublicKey"`
	WrapAndUnwrapSol          bool             `json:"wrapAndUnwrapSol"`
	UseSharedAccounts         bool             `json:"useSharedAccounts"`
	AsLegacyTransaction       bool             `json:"asLegacyTransaction"`
	PrioritizationFeeLamports interface{}      `json:"prioritizationFeeLamports"`
	DynamicComputeUnitLimit   bool             `json:"dynamicComputeUnitLimit"`
	DynamicSlippage           *DynamicSlippage `json:"dynamicSlippage,omitempty"`
	SkipUserAccountsRpcCalls  bool             `json:"skipUserAccountsRpcCalls"`
}

type DynamicSlippage struct {
	MinBps int `json:"minBps,omitempty"`
	MaxBps int `json:"maxBps,omitempty"`
}

type SwapResponse struct {
	SwapTransaction      string              `json:"swapTransaction"`
	LastValidBlockHeight int64               `json:"lastValidBlockHeight"`
	ComputeUnitLimit     int64               `json:"computeUnitLimit"`
	PrioritizationType   *PrioritizationType `json:"prioritizationType,omitempty"`
	SimulationError      json.RawMessage     `json:"simulationError,omitempty"`
}

type PrioritizationType struct {
	ComputeBudget *ComputeBudget `json:"computeBudget,omitempty"`
}

type ComputeBudget struct {
	MicroLamports          int64 `json:"microLamports"`
	EstimatedMicroLamports int64 `json:"estimatedMicroLamports"`
}

// selectOutputToken позволяет пользователю выбрать токен назначения
func selectOutputToken() {
	fmt.Println("\n🪙 === Выбор токена для свапа ===")
	fmt.Printf("📍 Текущий токен: %s (%s)\n\n", currentOutputToken.Symbol, currentOutputToken.Name)
	
	fmt.Println("Доступные токены:")
	for i, token := range availableTokens {
		if token.Mint == currentOutputToken.Mint {
			fmt.Printf("%d. %s (%s) ✅ текущий\n", i+1, token.Symbol, token.Name)
		} else {
			fmt.Printf("%d. %s (%s)\n", i+1, token.Symbol, token.Name)
		}
	}
	
	fmt.Print("\nВыберите токен (1-6) или 0 для отмены: ")
	
	reader := bufio.NewReader(os.Stdin)
	choice, err := reader.ReadString('\n')
	if err != nil {
		fmt.Printf("❌ Ошибка чтения ввода: %v\n", err)
		return
	}
	choice = strings.TrimSpace(choice)
	
	if choice == "0" {
		fmt.Println("❌ Отменено")
		return
	}
	
	choiceNum, err := strconv.Atoi(choice)
	if err != nil || choiceNum < 1 || choiceNum > len(availableTokens) {
		fmt.Printf("❌ Неверный выбор: %s. Выберите число от 1 до %d.\n", choice, len(availableTokens))
		return
	}
	
	selectedToken := availableTokens[choiceNum-1]
	if selectedToken.Mint == currentOutputToken.Mint {
		fmt.Printf("ℹ️ Токен %s уже выбран\n", selectedToken.Symbol)
		return
	}
	
	currentOutputToken = selectedToken
	fmt.Printf("✅ Выбран новый токен: %s (%s)\n", currentOutputToken.Symbol, currentOutputToken.Name)
}

func main() {
	err := godotenv.Load()
	if err != nil {
		log.Fatal("Error loading .env file")
	}
	privateKeyStr := os.Getenv("SOLANA_PRIVATE_KEY")
	if privateKeyStr == "" {
		log.Fatal("SOLANA_PRIVATE_KEY not set in .env file")
	}

	ctx := context.Background()
	client := rpc.New(RPC_URL)

	payer, err := solana.PrivateKeyFromBase58(privateKeyStr)
	if err != nil {
		log.Fatalf("❌ Неверный приватный ключ: %v", err)
	}

	fmt.Printf("💼 Wallet: %s\n", payer.PublicKey())
	fmt.Printf("🪙 Текущий токен для свапа: %s (%s)\n\n", currentOutputToken.Symbol, currentOutputToken.Name)

	// Главное меню
	for {
		fmt.Println("🎯 === Главное меню ===")
		fmt.Println("1. Выполнить свап SOL → " + currentOutputToken.Symbol)
		fmt.Println("2. Выйти")
		fmt.Println("3. Сменить токен для свапа")
		fmt.Print("\nВаш выбор (1, 2 или 3): ")

		reader := bufio.NewReader(os.Stdin)
		choice, err := reader.ReadString('\n')
		if err != nil {
			log.Fatalf("❌ Ошибка чтения ввода: %v", err)
		}
		choice = strings.TrimSpace(choice)

		switch choice {
		case "1":
			performSwap(ctx, client, payer)
		case "2":
			fmt.Println("👋 До свидания!")
			return
		case "3":
			selectOutputToken()
		default:
			fmt.Printf("❌ Неверный выбор: %s. Выберите 1, 2 или 3.\n\n", choice)
		}
	}
}

func performSwap(ctx context.Context, client *rpc.Client, payer solana.PrivateKey) {
	fmt.Printf("🔄 === Jupiter Swap: SOL → %s ===\n\n", currentOutputToken.Symbol)

	inputMint := WSOL_MINT
	outputMint := currentOutputToken.Mint
	outputMintPK := solana.MustPublicKeyFromBase58(outputMint)
	maxAmount, err := calculateMaxSwapLamports(ctx, client, payer.PublicKey(), outputMintPK)
	if err != nil {
		log.Fatalf("❌ Ошибка расчёта максимальной суммы: %v", err)
	}

	balResp, err := client.GetBalance(ctx, payer.PublicKey(), rpc.CommitmentProcessed)
	if err != nil {
		log.Fatalf("❌ Не удалось получить баланс: %v", err)
	}
	rentAcc, err := client.GetMinimumBalanceForRentExemption(ctx, 165, rpc.CommitmentFinalized)
	if err != nil {
		log.Fatalf("❌ Не удалось получить ренту: %v", err)
	}
	outputATAForInfo, _, err := solana.FindAssociatedTokenAddress(payer.PublicKey(), outputMintPK)
	if err != nil {
		log.Fatalf("❌ Ошибка деривации ATA: %v", err)
	}
	ataExistsForInfo := accountExists(ctx, client, outputATAForInfo)
	buffer := uint64(5000)
	required := uint64(rentAcc) + buffer
	if !ataExistsForInfo {
		required += uint64(rentAcc)
	}
	fmt.Printf("💰 Баланс: %d лампортов (~%s SOL)\n", balResp.Value, formatLamportsUint(balResp.Value))
	if ataExistsForInfo {
		fmt.Printf("📦 Рента: WSOL=%d лампортов, ATA уже существует\n", rentAcc)
	} else {
		fmt.Printf("📦 Рента: WSOL=%d лампортов, ATA=%d лампортов\n", rentAcc, rentAcc)
	}
	fmt.Printf("🧮 Минимально нужно: %d лампортов (~%s SOL)\n", required, formatLamportsUint(required))
	fmt.Printf("➡️ Доступно для свопа: %d лампортов (~%s SOL)\n", maxAmount, formatLamportsUint(maxAmount))

	fmt.Println("\n🎯 Выберите сумму для свопа:")
	fmt.Println("1. Ввести свою сумму в SOL")
	fmt.Println("2. Использовать минимальную сумму (0.00001 SOL)")
	fmt.Println("3. Максимальная сумма")
	fmt.Print("\nВаш выбор (1, 2 или 3): ")

	reader := bufio.NewReader(os.Stdin)
	choice, err := reader.ReadString('\n')
	if err != nil {
		log.Fatalf("❌ Ошибка чтения ввода: %v", err)
	}
	choice = strings.TrimSpace(choice)

	var initialAmount uint64
	var usingMinSelection bool
	switch choice {
	case "1":
		fmt.Print("💰 Введите сумму в SOL (например, 0.01): ")
		amountStr, err := reader.ReadString('\n')
		if err != nil {
			log.Fatalf("❌ Ошибка чтения ввода: %v", err)
		}
		amountStr = strings.TrimSpace(amountStr)

		amountSOL, err := strconv.ParseFloat(amountStr, 64)
		if err != nil || amountSOL <= 0 {
			log.Fatalf("❌ Неверная сумма: %s", amountStr)
		}
		initialAmount = uint64(amountSOL * 1_000_000_000)

	case "2":
		initialAmount = 10000 // стартовое значение (минимальная сумма свопа)
		usingMinSelection = true
		fmt.Printf("✅ Выбрана минимальная сумма: %s SOL\n", formatLamportsUint(initialAmount))

	case "3":
		initialAmount = maxAmount // используем максимально доступную сумму
		fmt.Printf("✅ Выбрана максимальная сумма: %s SOL\n", formatLamportsUint(initialAmount))

	default:
		log.Fatalf("❌ Неверный выбор: %s. Выберите 1, 2 или 3.", choice)
	}

	// Проверяем доступный баланс
	if maxAmount < 10000 {
		log.Fatalf("❌ Недостаточно SOL для свапа после учёта ренты и комиссий. Пополните кошелёк.")
	}

	// Ограничиваем доступным максимумом
	if initialAmount > maxAmount {
		fmt.Printf("ℹ️ Запрошенная сумма %d превышает доступную, будет использовано %d.\n", initialAmount, maxAmount)
		initialAmount = maxAmount
	}
	if initialAmount < 10000 {
		log.Fatalf("❌ Слишком маленькая сумма для свопа (%d лампортов).", initialAmount)
	}
	amount := strconv.FormatUint(initialAmount, 10)

	slippageBps := 50

	fmt.Println("📊 Получение quote...")
	quote, err := getQuote(inputMint, outputMint, amount, slippageBps)
	if err != nil {
		log.Fatalf("❌ Ошибка получения quote: %v", err)
	}
	fmt.Printf("✅ Quote получен: %s SOL -> %s USDC\n", formatLamports(quote.InAmount), formatUSDC(quote.OutAmount))

	outputATA, _, err := solana.FindAssociatedTokenAddress(payer.PublicKey(), outputMintPK)
	if err != nil {
		log.Fatalf("❌ Ошибка деривации ATA: %v", err)
	}
	ataExists := accountExists(ctx, client, outputATA)
	if !ataExists {
		balResp, err := client.GetBalance(ctx, payer.PublicKey(), rpc.CommitmentProcessed)
		if err != nil {
			log.Fatalf("❌ Не удалось получить баланс: %v", err)
		}
		// Минимальная рента для SPL-аккаунта: 165 байт
		rentResp, err := client.GetMinimumBalanceForRentExemption(ctx, 165, rpc.CommitmentFinalized)
		if err != nil {
			log.Fatalf("❌ Не удалось получить ренту: %v", err)
		}
		minFeeLamports := uint64(5000)
		if balResp.Value < (rentResp + minFeeLamports) {
			log.Fatalf("❌ Недостаточно SOL для ренты ATA (нужно минимум %d лампортов, баланс %d). Пополните кошелёк.", rentResp+minFeeLamports, balResp.Value)
		}
		fmt.Println("ℹ️ ATA для токена вывода отсутствует, ренты достаточно — Jupiter создаст ATA в транзакции.")
	}

	swapRespForCheck, err := buildSwapTransaction(quote, payer.PublicKey().String(), true)
	if err != nil {
		log.Fatalf("❌ Ошибка построения транзакции для предварительной оценки: %v", err)
	}

	var priorityLamports uint64
	if swapRespForCheck.PrioritizationType != nil && swapRespForCheck.PrioritizationType.ComputeBudget != nil && swapRespForCheck.ComputeUnitLimit > 0 {
		est := swapRespForCheck.PrioritizationType.ComputeBudget.EstimatedMicroLamports
		limit := swapRespForCheck.ComputeUnitLimit
		if est > 0 && limit > 0 {
			tip := uint64(math.Ceil(float64(est) * float64(limit) / 1_000_000.0))
			priorityLamports = tip
		}
	}
	const extraBuffer uint64 = 20000
	if priorityLamports > 0 {
		if usingMinSelection {
			// В режиме минимальной суммы обеспечиваем 10_000 лампортов для свопа сверху комиссий
			safeAmount := uint64(10000)
			required := priorityLamports + extraBuffer + safeAmount
			if required > maxAmount {
				log.Fatalf("❌ Недостаточно баланса для минимальной суммы с комиссиями (нужно ~%d лампортов, доступно %d).", required, maxAmount)
			}
			amount = strconv.FormatUint(safeAmount, 10)
			fmt.Printf("🔧 Минимальный режим: приоритетная комиссия ~%d лампортов, буфер %d, итоговый расход %d лампортов (~%s SOL), сумма свопа %d лампортов\n", priorityLamports, extraBuffer, required, formatLamportsUint(required), safeAmount)

			swapRespForCheck, err = buildSwapTransaction(quote, payer.PublicKey().String(), true)
			if err != nil {
				log.Fatalf("❌ Ошибка построения транзакции для проверки размера: %v", err)
			}

			initialAmount = required
		} else {
			// Обычный режим: проверяем, что общий баланс покрывает сумму свопа + комиссии
			totalRequired := initialAmount + priorityLamports + extraBuffer
			if totalRequired > maxAmount {
				// Если не хватает, уменьшаем сумму свопа
				safeAmount := maxAmount - priorityLamports - extraBuffer
				if safeAmount <= 0 {
					log.Fatalf("❌ Недостаточно баланса для свопа с учётом комиссий (нужно минимум %d лампортов для комиссий, доступно %d).", priorityLamports+extraBuffer, maxAmount)
				}
				amount = strconv.FormatUint(safeAmount, 10)
				fmt.Printf("🔧 Корректировка суммы: приоритетная комиссия ~%d лампортов, буфер %d, новая сумма %d лампортов (~%s SOL)\n", priorityLamports, extraBuffer, safeAmount, formatLamportsUint(safeAmount))

				// Получаем новый quote с обновлённой суммой
				quote, err = getQuote(inputMint, outputMint, amount, slippageBps)
				if err != nil {
					log.Fatalf("❌ Ошибка получения обновлённого quote: %v", err)
				}
				fmt.Printf("✅ Обновлённый quote: %s SOL -> %s USDC\n", formatLamports(quote.InAmount), formatUSDC(quote.OutAmount))

				// Перестраиваем черновую транзакцию для проверки размера с новой суммой
				swapRespForCheck, err = buildSwapTransaction(quote, payer.PublicKey().String(), true)
				if err != nil {
					log.Fatalf("❌ Ошибка построения транзакции для проверки размера: %v", err)
				}

				// Обновляем выбранную сумму для дальнейших шагов
				initialAmount = safeAmount
			} else {
				fmt.Printf("✅ Баланс достаточен: сумма свопа %d + комиссии ~%d = %d лампортов (доступно %d)\n", initialAmount, priorityLamports+extraBuffer, totalRequired, maxAmount)
			}
		}
	}

	txBytes, _ := base64.StdEncoding.DecodeString(swapRespForCheck.SwapTransaction)
	// Добавляем запас ~50 bytes для приоритетных комиссий при выборе типа транзакции
	priorityBuffer := 50
	
	var asLegacy bool
	if len(txBytes)+priorityBuffer > 1232 {
		asLegacy = false
		fmt.Printf("⚠️ Транзакция большая (%d bytes + %d buffer = %d). Используем Versioned Transaction v0 с lookup tables.\n", len(txBytes), priorityBuffer, len(txBytes)+priorityBuffer)
	} else {
		asLegacy = true
		fmt.Printf("✅ Размер транзакции в норме (%d bytes + %d buffer = %d), используем legacy.\n", len(txBytes), priorityBuffer, len(txBytes)+priorityBuffer)
	}

	fmt.Println("🔨 Построение финальной транзакции...")
	swapResp, err := buildSwapTransaction(quote, payer.PublicKey().String(), asLegacy)
	
	if err != nil {
		log.Fatalf("❌ Ошибка построения транзакции: %v", err)
	}

	if swapResp.PrioritizationType != nil && swapResp.PrioritizationType.ComputeBudget != nil {
		cb := swapResp.PrioritizationType.ComputeBudget
		fmt.Printf("⚙️ Приоритизация: microLamports=%d, estimated=%d, CU limit=%d\n", cb.MicroLamports, cb.EstimatedMicroLamports, swapResp.ComputeUnitLimit)
	}
	if swapResp.LastValidBlockHeight > 0 {
		fmt.Printf("📏 LastValidBlockHeight: %d\n", swapResp.LastValidBlockHeight)
	}

	txData, err := base64.StdEncoding.DecodeString(swapResp.SwapTransaction)
	if err != nil {
		log.Fatalf("❌ Ошибка decode: %v", err)
	}

	finalTxSize := len(txData)
	
	// 🎯 КАСКАДНАЯ СИСТЕМА ОБРАБОТКИ БОЛЬШИХ ТРАНЗАКЦИЙ
	normalLimits := map[bool]int{true: 1232, false: 1644}
	
	maxSize := normalLimits[asLegacy]
	shouldTriggerCascade := finalTxSize > maxSize
	
	if shouldTriggerCascade {
		txType := map[bool]string{true: "legacy", false: "versioned v0"}[asLegacy]
		
		fmt.Printf("⚠️ Транзакция %d bytes > %d (%s). Запуск каскадной системы...\n", finalTxSize, maxSize, txType)
		
		// 🔄 СПОСОБ 1: Агрессивное сжатие (повторный запрос с дополнительными параметрами)
		fmt.Println("🔧 Способ 1: Пробуем агрессивное сжатие...")
		compressedQuote, err := getQuoteWithCompression(inputMint, outputMint, amount, slippageBps)
		if err == nil {
			compressedSwapResp, err := buildSwapTransaction(compressedQuote, payer.PublicKey().String(), asLegacy)
			if err == nil {
				compressedTxData, err := base64.StdEncoding.DecodeString(compressedSwapResp.SwapTransaction)
				if err == nil && len(compressedTxData) <= maxSize {
					fmt.Printf("✅ Сжатие успешно! %d → %d bytes\n", finalTxSize, len(compressedTxData))
					txData = compressedTxData
					finalTxSize = len(txData)
					swapResp = compressedSwapResp
					goto TransactionReady
				}
			}
		}
		fmt.Printf("❌ Способ 1 не сработал. Размер: %d bytes\n", finalTxSize)
		
		// 🔄 СПОСОБ 2: Уменьшение суммы на 20%
		fmt.Println("🔧 Способ 2: Уменьшаем сумму на 20%...")
		reducedAmount := reduceAmount(amount, 0.8) // 80% от исходной суммы
		reducedQuote, err := getQuote(inputMint, outputMint, reducedAmount, slippageBps)
		if err == nil {
			reducedSwapResp, err := buildSwapTransaction(reducedQuote, payer.PublicKey().String(), asLegacy)
			if err == nil {
				reducedTxData, err := base64.StdEncoding.DecodeString(reducedSwapResp.SwapTransaction)
				if err == nil && len(reducedTxData) <= maxSize {
					fmt.Printf("✅ Уменьшение суммы успешно! %s → %s, размер: %d bytes\n", amount, reducedAmount, len(reducedTxData))
					txData = reducedTxData
					finalTxSize = len(txData)
					swapResp = reducedSwapResp
					goto TransactionReady
				}
			}
		}
		fmt.Printf("❌ Способ 2 не сработал. Размер: %d bytes\n", finalTxSize)
		
		// 🔄 СПОСОБ 3: Разбиение на части (только для больших сумм)
		fmt.Println("🔧 Способ 3: Разбиваем на 2 транзакции...")
		if executeSplitSwap(inputMint, outputMint, amount, slippageBps, &payer, client, ctx) {
			fmt.Println("✅ Разбиение на части успешно выполнено!")
			return
		}
		fmt.Println("❌ Способ 3 не сработал.")
		
		// 💥 Все способы не сработали
		log.Fatalf("❌ Все способы обработки большой транзакции не сработали. Финальный размер: %d bytes (max: %d)", finalTxSize, maxSize)
	}
	
	TransactionReady:
	fmt.Printf("✅ Финальная транзакция: %d bytes (%s)\n", finalTxSize, map[bool]string{true: "legacy", false: "versioned v0"}[asLegacy])

	var txSignature solana.Signature

	if asLegacy {
		// Работаем с Legacy Transaction
		var legacyTx solana.Transaction
		if err := bin.NewBinDecoder(txData).Decode(&legacyTx); err != nil {
			log.Fatalf("❌ Ошибка десериализации Legacy TX: %v", err)
		}

		_, err = legacyTx.Sign(func(key solana.PublicKey) *solana.PrivateKey {
			if key.Equals(payer.PublicKey()) {
				return &payer
			}
			return nil
		})
		if err != nil {
			log.Fatalf("❌ Ошибка подписи Legacy TX: %v", err)
		}
		fmt.Println("🚀 Отправка транзакции в сеть...")
		sig, err := client.SendTransactionWithOpts(ctx, &legacyTx, rpc.TransactionOpts{
			SkipPreflight:       false,
			PreflightCommitment: rpc.CommitmentProcessed,
		})
		if err != nil {
			log.Fatalf("❌ Ошибка отправки: %v", err)
		}
		txSignature = sig

	} else {
		var vTx solana.Transaction
		if err := bin.NewBinDecoder(txData).Decode(&vTx); err != nil {
			log.Fatalf("❌ Ошибка десериализации Versioned TX: %v", err)
		}
		_, err = vTx.Sign(func(key solana.PublicKey) *solana.PrivateKey {
			if key.Equals(payer.PublicKey()) {
				return &payer
			}
			return nil
		})
		if err != nil {
			log.Fatalf("❌ Ошибка подписи Versioned TX: %v", err)
		}
		fmt.Println("🚀 Отправка транзакции в сеть...")
		sig, err := client.SendTransactionWithOpts(ctx, &vTx, rpc.TransactionOpts{
			SkipPreflight:       false,
			PreflightCommitment: rpc.CommitmentProcessed,
		})
		if err != nil {
			log.Fatalf("❌ Ошибка отправки: %v", err)
		}
		txSignature = sig
	}

	fmt.Printf("✅ Транзакция отправлена!\n")
	fmt.Printf("📝 Signature: %s\n", txSignature)
	fmt.Printf("🔗 Explorer: https://solscan.io/tx/%s\n\n", txSignature)

	awaitConfirmation(ctx, client, txSignature)
}

func awaitConfirmation(ctx context.Context, client *rpc.Client, sig solana.Signature) {
	fmt.Println("⏳ Ожидание подтверждения (может занять до 1 минуты)...")
	confirmed := false
	maxAttempts := 30
	for i := 0; i < maxAttempts; i++ {
		time.Sleep(2 * time.Second)
		status, err := client.GetSignatureStatuses(ctx, true, sig)
		if err != nil {
			fmt.Printf("   Попытка %d: ошибка проверки статуса: %v\n", i+1, err)
			continue
		}
		if status != nil && len(status.Value) > 0 && status.Value[0] != nil {
			s := status.Value[0]
			if s.Err != nil {
				log.Fatalf("\n❌ Транзакция провалилась: %v", s.Err)
			}
			fmt.Printf("   Статус: %s (слот: %d)\n", s.ConfirmationStatus, s.Slot)
			if s.ConfirmationStatus == rpc.ConfirmationStatusConfirmed || s.ConfirmationStatus == rpc.ConfirmationStatusFinalized {
				confirmed = true
				break
			}
		}
	}
	if !confirmed {
		fmt.Println("\n⚠️  Таймаут ожидания подтверждения")
	} else {
		fmt.Printf("\n🎉 Swap успешно выполнен!\n")
	}
	fmt.Printf("🔗 https://solscan.io/tx/%s\n", sig)
}

func collectAddressesFromQuote(quote *QuoteResponse) []solana.PublicKey {
	addressMap := make(map[solana.PublicKey]bool)
	for _, market := range quote.MarketInfos {
		if pk, err := solana.PublicKeyFromBase58(market.ID); err == nil {
			addressMap[pk] = true
		}
		if pk, err := solana.PublicKeyFromBase58(market.InputMint); err == nil {
			addressMap[pk] = true
		}
		if pk, err := solana.PublicKeyFromBase58(market.OutputMint); err == nil {
			addressMap[pk] = true
		}
		if market.LpFee.Mint != "" {
			if pk, err := solana.PublicKeyFromBase58(market.LpFee.Mint); err == nil {
				addressMap[pk] = true
			}
		}
		if market.PlatformFee.Mint != "" {
			if pk, err := solana.PublicKeyFromBase58(market.PlatformFee.Mint); err == nil {
				addressMap[pk] = true
			}
		}
	}

	addressMap[solana.TokenProgramID] = true
	addressMap[associatedtokenaccount.ProgramID] = true
	addressMap[system.ProgramID] = true

	for _, route := range quote.RoutePlan {
		if swap, ok := route["swap"].(map[string]interface{}); ok {
			if id, ok := swap["id"].(string); ok {
				if pk, err := solana.PublicKeyFromBase58(id); err == nil {
					addressMap[pk] = true
				}
			}
		}
	}

	addresses := make([]solana.PublicKey, 0, len(addressMap))
	for addr := range addressMap {
		addresses = append(addresses, addr)
	}
	return addresses
}



func getQuote(inputMint, outputMint, amount string, slippageBps int) (*QuoteResponse, error) {
	url := fmt.Sprintf("%s?inputMint=%s&outputMint=%s&amount=%s&slippageBps=%d",
		JUPITER_QUOTE, inputMint, outputMint, amount, slippageBps)

	resp, err := http.Get(url)
	if err != nil {
		return nil, fmt.Errorf("HTTP error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("API error %d: %s", resp.StatusCode, body)
	}

	var quote QuoteResponse
	if err := json.NewDecoder(resp.Body).Decode(&quote); err != nil {
		return nil, fmt.Errorf("decode error: %w", err)
	}

	return &quote, nil
}


func buildSwapTransaction(quote *QuoteResponse, userPublicKey string, asLegacy bool) (*SwapResponse, error) {
	req := SwapRequest{
		QuoteResponse:             *quote,
		UserPublicKey:             userPublicKey,
		WrapAndUnwrapSol:          true,
		AsLegacyTransaction:       asLegacy,
		UseSharedAccounts:         true,
		DynamicComputeUnitLimit:   true,
		// SkipUserAccountsRpcCalls = true для versioned transactions автоматически
		// включает Address Lookup Tables (ALT), что значительно уменьшает размер транзакции
		SkipUserAccountsRpcCalls:  !asLegacy,
		PrioritizationFeeLamports: "auto",
		DynamicSlippage:           &DynamicSlippage{MinBps: 50, MaxBps: 150},
	}

	// Примечание: Jupiter API v6 автоматически включает lookup tables для versioned transactions.
	// Больше не нужно вручную запрашивать lookup table accounts через отдельный endpoint.

	jsonData, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal error: %w", err)
	}

	resp, err := http.Post(JUPITER_SWAP, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("HTTP error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("API error %d: %s", resp.StatusCode, body)
	}

	var swapResp SwapResponse
	if err := json.NewDecoder(resp.Body).Decode(&swapResp); err != nil {
		return nil, fmt.Errorf("decode error: %w", err)
	}

	return &swapResp, nil
}

func sendTransaction(ctx context.Context, client *rpc.Client, payer solana.PrivateKey, instructions []solana.Instruction) (solana.Signature, error) {
	recent, err := client.GetLatestBlockhash(ctx, rpc.CommitmentFinalized)
	if err != nil {
		return solana.Signature{}, fmt.Errorf("get blockhash: %w", err)
	}

	tx, err := solana.NewTransaction(
		instructions,
		recent.Value.Blockhash,
		solana.TransactionPayer(payer.PublicKey()),
	)
	if err != nil {
		return solana.Signature{}, fmt.Errorf("create tx: %w", err)
	}

	_, err = tx.Sign(func(key solana.PublicKey) *solana.PrivateKey {
		if key.Equals(payer.PublicKey()) {
			return &payer
		}
		return nil
	})
	if err != nil {
		return solana.Signature{}, fmt.Errorf("sign tx: %w", err)
	}

	sig, err := client.SendTransactionWithOpts(ctx, tx, rpc.TransactionOpts{
		SkipPreflight:       false,
		PreflightCommitment: rpc.CommitmentProcessed,
	})
	if err != nil {
		return solana.Signature{}, fmt.Errorf("send tx: %w", err)
	}

	return sig, nil
}

func formatLamports(lamportsStr string) string {
	var lamports int64
	fmt.Sscanf(lamportsStr, "%d", &lamports)
	sol := float64(lamports) / 1e9
	return fmt.Sprintf("%.4f", sol)
}

func formatUSDC(usdcStr string) string {
	var usdc int64
	fmt.Sscanf(usdcStr, "%d", &usdc)
	dollars := float64(usdc) / 1e6
	return fmt.Sprintf("%.2f", dollars)
}

func formatLamportsUint(l uint64) string {
	sol := float64(l) / 1e9
	return fmt.Sprintf("%.4f", sol)
}

func accountExists(ctx context.Context, client *rpc.Client, pub solana.PublicKey) bool {
	info, err := client.GetAccountInfo(ctx, pub)
	if err != nil {
		return false
	}
	return info.Value != nil
}

// calculateMaxSwapLamports вычисляет максимально возможную сумму свопа в лампортах,
// учитывая ренту для временного WSOL-аккаунта, возможную ренту для ATA вывода и небольшой буфер на комиссии.
func calculateMaxSwapLamports(ctx context.Context, client *rpc.Client, payerPK solana.PublicKey, outputMintPK solana.PublicKey) (uint64, error) {
	balResp, err := client.GetBalance(ctx, payerPK, rpc.CommitmentProcessed)
	if err != nil {
		return 0, fmt.Errorf("get balance: %w", err)
	}

	rentAcc, err := client.GetMinimumBalanceForRentExemption(ctx, 165, rpc.CommitmentFinalized)
	if err != nil {
		return 0, fmt.Errorf("get rent: %w", err)
	}

	outputATA, _, err := solana.FindAssociatedTokenAddress(payerPK, outputMintPK)
	if err != nil {
		return 0, fmt.Errorf("derive ATA: %w", err)
	}
	ataExists := accountExists(ctx, client, outputATA)

	// Минимальный буфер на комиссии
	const buffer uint64 = 5000

	// Требуемый запас: рента для временного WSOL аккаунта + буфер + (рента для ATA, если её нет)
	required := uint64(rentAcc) + buffer
	if !ataExists {
		required += uint64(rentAcc)
	}

	if balResp.Value <= required {
		return 0, nil
	}

	// Доступно для свопа
	return balResp.Value - required, nil
}

// 🔧 ФУНКЦИИ ДЛЯ КАСКАДНОЙ СИСТЕМЫ



// getQuoteWithCompression получает quote с дополнительными параметрами для агрессивного сжатия
func getQuoteWithCompression(inputMint, outputMint, amount string, slippageBps int) (*QuoteResponse, error) {
	// Добавляем параметры для более агрессивного сжатия:
	// - restrictIntermediateTokens=true (ограничить промежуточные токены)
	// - maxAccounts=20 (ограничить количество аккаунтов)
	// - onlyDirectRoutes=true (только прямые маршруты)
	url := fmt.Sprintf("%s?inputMint=%s&outputMint=%s&amount=%s&slippageBps=%d&restrictIntermediateTokens=true&maxAccounts=20&onlyDirectRoutes=true",
		JUPITER_QUOTE, inputMint, outputMint, amount, slippageBps)

	resp, err := http.Get(url)
	if err != nil {
		return nil, fmt.Errorf("HTTP error: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("API error %d: %s", resp.StatusCode, body)
	}

	var quote QuoteResponse
	if err := json.NewDecoder(resp.Body).Decode(&quote); err != nil {
		return nil, fmt.Errorf("decode error: %w", err)
	}

	return &quote, nil
}

// reduceAmount уменьшает сумму на указанный коэффициент
func reduceAmount(amount string, factor float64) string {
	var amountInt int64
	fmt.Sscanf(amount, "%d", &amountInt)
	reducedAmount := int64(float64(amountInt) * factor)
	return fmt.Sprintf("%d", reducedAmount)
}

// executeSplitSwap выполняет разбиение большого свопа на несколько меньших транзакций
func executeSplitSwap(inputMint, outputMint, amount string, slippageBps int, payer *solana.PrivateKey, client *rpc.Client, ctx context.Context) bool {
	var amountInt int64
	fmt.Sscanf(amount, "%d", &amountInt)
	
	// Разбиваем на 2 части
	part1 := amountInt / 2
	part2 := amountInt - part1
	
	fmt.Printf("🔄 Часть 1: %d лампортов\n", part1)
	
	// Выполняем первую часть
	if !executeSingleSwap(inputMint, outputMint, fmt.Sprintf("%d", part1), slippageBps, payer, client, ctx) {
		return false
	}
	
	fmt.Printf("🔄 Часть 2: %d лампортов\n", part2)
	
	// Выполняем вторую часть
	return executeSingleSwap(inputMint, outputMint, fmt.Sprintf("%d", part2), slippageBps, payer, client, ctx)
}

// executeSingleSwap выполняет один своп (вспомогательная функция для разбиения)
func executeSingleSwap(inputMint, outputMint, amount string, slippageBps int, payerKey *solana.PrivateKey, client *rpc.Client, ctx context.Context) bool {
	quote, err := getQuote(inputMint, outputMint, amount, slippageBps)
	if err != nil {
		fmt.Printf("❌ Ошибка получения quote: %v\n", err)
		return false
	}
	
	// Определяем тип транзакции
	addresses := collectAddressesFromQuote(quote)
	draftTxSize := len(addresses)*32 + 200 // Примерная оценка
	asLegacy := draftTxSize <= 1232
	
	swapResp, err := buildSwapTransaction(quote, payerKey.PublicKey().String(), asLegacy)
	if err != nil {
		fmt.Printf("❌ Ошибка создания транзакции: %v\n", err)
		return false
	}
	
	txData, err := base64.StdEncoding.DecodeString(swapResp.SwapTransaction)
	if err != nil {
		fmt.Printf("❌ Ошибка decode: %v\n", err)
		return false
	}
	
	finalTxSize := len(txData)
	normalLimits := map[bool]int{true: 1232, false: 1644}
	
	maxSize := normalLimits[asLegacy]
	
	if finalTxSize > maxSize {
		fmt.Printf("❌ Транзакция части слишком большая: %d > %d bytes\n", finalTxSize, maxSize)
		return false
	}
	
	fmt.Printf("✅ Часть готова: %d bytes (%s)\n", finalTxSize, map[bool]string{true: "legacy", false: "versioned v0"}[asLegacy])
	
	// Подписываем и отправляем
	var txSignature solana.Signature
	
	if asLegacy {
		var legacyTx solana.Transaction
		if err := bin.NewBinDecoder(txData).Decode(&legacyTx); err != nil {
			fmt.Printf("❌ Ошибка десериализации Legacy TX: %v\n", err)
			return false
		}
		
		_, err = legacyTx.Sign(func(key solana.PublicKey) *solana.PrivateKey {
			if key.Equals(payerKey.PublicKey()) {
				return payerKey
			}
			return nil
		})
		if err != nil {
			fmt.Printf("❌ Ошибка подписи Legacy TX: %v\n", err)
			return false
		}
		
		sig, err := client.SendTransactionWithOpts(ctx, &legacyTx, rpc.TransactionOpts{
			SkipPreflight:       false,
			PreflightCommitment: rpc.CommitmentProcessed,
		})
		if err != nil {
			fmt.Printf("❌ Ошибка отправки Legacy TX: %v\n", err)
			return false
		}
		txSignature = sig
	} else {
		var vTx solana.Transaction
		if err := bin.NewBinDecoder(txData).Decode(&vTx); err != nil {
			fmt.Printf("❌ Ошибка десериализации Versioned TX: %v\n", err)
			return false
		}
		
		_, err = vTx.Sign(func(key solana.PublicKey) *solana.PrivateKey {
			if key.Equals(payerKey.PublicKey()) {
				return payerKey
			}
			return nil
		})
		if err != nil {
			fmt.Printf("❌ Ошибка подписи Versioned TX: %v\n", err)
			return false
		}
		
		sig, err := client.SendTransactionWithOpts(ctx, &vTx, rpc.TransactionOpts{
			SkipPreflight:       false,
			PreflightCommitment: rpc.CommitmentProcessed,
		})
		if err != nil {
			fmt.Printf("❌ Ошибка отправки Versioned TX: %v\n", err)
			return false
		}
		txSignature = sig
	}
	
	fmt.Printf("🚀 Часть отправлена: %s\n", txSignature)
	
	// Ждем подтверждения используя существующую функцию
	fmt.Println("⏳ Ожидание подтверждения части...")
	awaitConfirmation(ctx, client, txSignature)
	
	fmt.Println("✅ Часть подтверждена!")
	return true
}
