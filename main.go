package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/alexanderthegreat96/mongo-db-api-go/api"
	"github.com/alexanderthegreat96/mongo-db-api-go/cli"
	"github.com/alexanderthegreat96/mongo-db-api-go/config"
	"github.com/alexanderthegreat96/mongo-db-api-go/driver"
	"github.com/common-nighthawk/go-figure"
)

// version is replaced at build time, see the Makefile
var version = "v1.1.0"

const maxRetries = 5
const retryInterval = 5 * time.Second

func main() {
	if err := cli.NewRootCommand(config.Load, runServer).Execute(); err != nil {
		os.Exit(1)
	}
}

func runServer(cfg *config.Config) error {
	logger := log.New(os.Stdout, "[MONGO-API]: ", log.Ldate|log.Ltime)

	mongoApiBanner := figure.NewColorFigure(fmt.Sprintf("MongoAPI %s", version), "", "blue", false)
	mongoApiBanner.Print()
	fmt.Println()

	logger.Printf("Configuration loaded from: %s", cfg.Source())

	logger.Println("Using MongoDB Server Information:")
	logger.Printf("MongoDB Host: %s", cfg.MongoHost())
	logger.Printf("MongoDB Port: %s", cfg.MongoPort())
	logger.Printf("MongoDB Username: %s", cfg.MongoUsername())
	logger.Printf("MongoDB Default Database: %s", cfg.MongoDatabase())
	logger.Printf("MongoDB Default Collection: %s", cfg.MongoTable())
	logger.Printf("Should wait for MongoDB to boot up: %t", cfg.WaitForMongo())
	logger.Printf("Wait time for MongoDB to boop up: %d", cfg.WaitSeconds())

	logger.Printf("API Host: %s", cfg.APIHost())
	logger.Printf("API Port: %s", cfg.APIPort())
	logger.Printf("Requires API Key: %t", !cfg.IsDev())
	if cfg.RateLimitPerMinute() > 0 {
		logger.Printf("Rate Limit: %d requests per minute, bursts of %d", cfg.RateLimitPerMinute(), cfg.RateLimitBurst())
	} else {
		logger.Println("Rate Limit: disabled")
	}

	if cfg.WaitForMongo() && cfg.WaitSeconds() > 0 {
		logger.Printf("Waiting %d seconds before attempting MongoDB connection...\n", cfg.WaitSeconds())
		for i := cfg.WaitSeconds(); i > 0; i-- {
			fmt.Printf("\r⏳ Connecting in %2d seconds... ", i)
			time.Sleep(1 * time.Second)
		}
		fmt.Println("\r🚀 Attempting to connect now...         ")
	}

	// every request shares the client opened here
	mongoDb := driver.MongoDB(cfg)
	if !waitForMongoConnection(mongoDb, logger) {
		return errors.New("unable to connect to the MongoDB server after multiple attempts")
	}

	logger.Println("API Information:")
	logger.Println("You may start sending requests to: http://" + cfg.APIHost() + ":" + cfg.APIPort())

	return api.RunApi(mongoDb, cfg)
}

func waitForMongoConnection(mongoDb *driver.MongoDBHandler, logger *log.Logger) bool {
	for i := 1; i <= maxRetries; i++ {
		if mongoDb.CanConnectToMongo() {
			logger.Println("Successfully connected to the MongoDB server.")
			return true
		}

		logger.Printf("Attempt %d/%d: Unable to connect to the MongoDB server. Retrying in %v...\n", i, maxRetries, retryInterval)
		time.Sleep(retryInterval)
	}

	return false
}
