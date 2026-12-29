package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/alexanderthegreat96/mongo-db-api-go/config"
	"github.com/emirpasic/gods/maps/linkedhashmap"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func MongoDB(cfg *config.Config) *MongoDBHandler {
	logger := log.New(os.Stdout, "[MONGO-DB-DRIVER]: ", log.Ldate|log.Ltime)

	return &MongoDBHandler{
		debug:          cfg.Debug(),
		limit:          0,
		perPage:        10,
		page:           1,
		sort:           []primitive.E{},
		query:          make(map[string]any),
		aggregateQuery: []any{},
		multipleWheres: false,

		host:          cfg.MongoHost(),
		port:          cfg.MongoPort(),
		dbName:        cfg.MongoDatabase(),
		tableName:     cfg.MongoTable(),
		username:      cfg.MongoUsername(),
		password:      cfg.MongoPassword(),
		useTimestamps: cfg.UseTimestamps(),

		timeNow:    time.Now(),
		client:     nil,
		db:         nil,
		collection: nil,
		logger:     logger,
	}
}

// NewSession returns a handler with its own query state that shares the
// underlying client. The builder methods modify the handler, so concurrent
// requests must each use their own session. Connect the parent first
// (CanConnectToMongo), otherwise every session opens its own client.
func (mh *MongoDBHandler) NewSession() *MongoDBHandler {
	session := *mh
	session.limit = 0
	session.page = 1
	session.perPage = 10
	session.innerPage = 0
	session.innerPerPage = 0
	session.timeNow = time.Now()
	session.ResetQuery()
	session.ResetSort()
	return &session
}

func convertMongoID(id any) string {
	if objID, ok := id.(primitive.ObjectID); ok {
		return objID.Hex()
	}
	return fmt.Sprintf("%v", id)
}

func (mh *MongoDBHandler) CanConnectToMongo() bool {
	if mh.client == nil {
		if err := mh.getConnection(); err.Error != "" {
			return false
		}
	}
	return true
}

func (mh *MongoDBHandler) getConnection() MongoError {
	mh.logger.Println("Connecting to Mongo Server...")

	if mh.client != nil {
		mh.logger.Println("Connection still active, using previous connection...")
		return MongoError{}
	}

	clientOptions := options.Client().ApplyURI("mongodb://" + mh.host + ":" + mh.port).
		SetAuth(options.Credential{
			Username: mh.username,
			Password: mh.password,
		}).
		SetMaxPoolSize(15)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	client, err := mongo.Connect(ctx, clientOptions)
	if err != nil {
		mh.logger.Printf("Connection to MongoDB server failed: %s", err.Error())
		return mh.newMongoError(500, err.Error())
	}

	ctxPing, cancelPing := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelPing()

	if err = client.Ping(ctxPing, nil); err != nil {
		mh.logger.Printf("Ping to MongoDB server failed: %s", err.Error())
		return mh.newMongoError(500, err.Error())
	}

	mh.client = client
	mh.db = mh.client.Database(mh.dbName)
	mh.collection = mh.db.Collection(mh.tableName)

	mh.logger.Println("Connection to Mongo Server successful!")
	return MongoError{}
}

// DB sets the database name.
func (mh *MongoDBHandler) DB(dbName string) *MongoDBHandler {
	mh.dbName = dbName
	if mh.client != nil {
		mh.db = mh.client.Database(dbName)
	}
	return mh
}

// Table sets the collection (table) name.
func (mh *MongoDBHandler) Table(tableName string) *MongoDBHandler {
	mh.tableName = tableName
	if mh.client != nil && mh.db != nil {
		mh.collection = mh.db.Collection(tableName)
	}
	return mh
}

func (mh *MongoDBHandler) Page(page int) *MongoDBHandler {
	mh.page = max(page, 1)
	return mh
}

func (mh *MongoDBHandler) PerPage(perPage int) *MongoDBHandler {
	if perPage > 0 {
		mh.perPage = min(perPage, maxPerPage)
	}
	return mh
}

func (mh *MongoDBHandler) InnerPage(p int) *MongoDBHandler {
	if p < 1 {
		p = 1
	}
	mh.innerPage = p
	return mh
}
func (mh *MongoDBHandler) InnerPerPage(n int) *MongoDBHandler {
	if n < 1 {
		n = 10
	}
	mh.innerPerPage = min(n, maxPerPage)
	return mh
}

// rejectFilter remembers a condition that could not be applied, so that the
// query is refused instead of running with a wider filter than requested.
func (mh *MongoDBHandler) rejectFilter(err error) *MongoDBHandler {
	if mh.filterErr == nil {
		mh.filterErr = err
	}
	return mh
}

// checkWriteFilter guards bulk updates and deletes against running unfiltered.
func (mh *MongoDBHandler) checkWriteFilter() error {
	if mh.filterErr != nil {
		return mh.filterErr
	}
	if len(mh.query) == 0 {
		return errors.New("a filter is required; to match every document use _id,exists,true")
	}
	return nil
}

func checkField(field string) error {
	if field == "" || strings.HasPrefix(field, "$") {
		return fmt.Errorf("invalid field name %q", field)
	}
	return nil
}

// normalizeIDValue turns hex strings into ObjectIDs. Other values are kept, as
// collections may use custom ids.
func normalizeIDValue(value any) any {
	switch v := value.(type) {
	case string:
		if objectID, err := primitive.ObjectIDFromHex(v); err == nil {
			return objectID
		}
	case []any:
		ids := make([]any, len(v))
		for i, item := range v {
			ids[i] = normalizeIDValue(item)
		}
		return ids
	}
	return value
}

func (mh *MongoDBHandler) Where(field string, operator string, value any) *MongoDBHandler {
	if err := checkField(field); err != nil {
		return mh.rejectFilter(err)
	}
	if field == "_id" {
		value = normalizeIDValue(value)
	}

	mappedValue, err := MapOperators(operator, value)
	if err != nil {
		return mh.rejectFilter(err)
	}

	if mh.query == nil {
		mh.query = make(map[string]any)
	}

	if !mh.multipleWheres && len(mh.query) == 0 {
		mh.query[field] = mappedValue
		return mh
	}

	if !mh.multipleWheres && len(mh.query) > 0 {
		var andConditions []any
		for k, v := range mh.query {
			andConditions = append(andConditions, map[string]any{k: v})
		}
		andConditions = append(andConditions, map[string]any{field: mappedValue})
		mh.query = map[string]any{"$and": andConditions}
		mh.multipleWheres = true
		return mh
	}

	if mh.multipleWheres {
		existingAnd, ok := mh.query["$and"].([]any)
		if !ok || existingAnd == nil {
			existingAnd = []any{}
		}
		existingAnd = append(existingAnd, map[string]any{field: mappedValue})
		mh.query["$and"] = existingAnd
		return mh
	}

	return mh
}

func (mh *MongoDBHandler) OrWhere(field, operator string, value any) *MongoDBHandler {
	if err := checkField(field); err != nil {
		return mh.rejectFilter(err)
	}
	if field == "_id" {
		value = normalizeIDValue(value)
	}
	orCondition := make(map[string]any)
	mappedValue, err := MapOperators(operator, value)
	if err != nil {
		return mh.rejectFilter(err)
	}
	orCondition[field] = mappedValue

	if _, ok := mh.query["$or"]; !ok {
		mh.query["$or"] = []any{}
	}
	mh.query["$or"] = append(mh.query["$or"].([]any), orCondition)
	return mh
}

func (mh *MongoDBHandler) SortBy(field, order string) *MongoDBHandler {
	var sortOrder int32 = -1
	if strings.ToLower(order) == "asc" {
		sortOrder = 1
	}
	mh.sort = append(mh.sort, primitive.E{Key: field, Value: sortOrder})
	return mh
}

func (mh *MongoDBHandler) GroupBy(field string) *MongoDBHandler {
	if mh.page < 1 {
		mh.page = 1
	}

	if mh.perPage < 1 {
		mh.perPage = 10
	}

	if mh.innerPage < 1 {
		mh.innerPage = 1
	}

	if mh.innerPerPage < 1 {
		mh.innerPerPage = 10
	}
	groupSkip := (mh.page - 1) * mh.perPage
	groupLimit := mh.perPage
	recordSkip := (mh.innerPage - 1) * mh.innerPerPage
	recordLimit := mh.innerPerPage

	var pipeline []any

	if len(mh.query) > 0 {
		pipeline = append(pipeline, bson.M{"$match": mh.query})
	}

	if len(mh.sort) > 0 {
		pipeline = append(pipeline, bson.M{"$sort": mh.sort})
	}

	pipeline = append(pipeline, bson.M{"$group": bson.M{
		"_id":           "$" + field,
		"records":       bson.M{"$push": "$$ROOT"},
		"total_records": bson.M{"$sum": 1},
	}})

	pipeline = append(pipeline, bson.M{"$skip": groupSkip})
	pipeline = append(pipeline, bson.M{"$limit": groupLimit})

	totalPagesExpr := bson.M{"$ceil": bson.M{
		"$divide": []any{"$total_records", recordLimit},
	}}

	pipeline = append(pipeline, bson.M{"$project": bson.M{
		"_id":           1,
		"total_records": 1,
		"records":       bson.M{"$slice": []any{"$records", recordSkip, recordLimit}},
		"inner_pagination": bson.M{
			"current_page": bson.M{"$literal": mh.innerPage},
			"per_page":     bson.M{"$literal": recordLimit},
			"total_pages":  totalPagesExpr,
			"last_page":    totalPagesExpr,
			"next_page": bson.M{"$cond": []any{
				bson.M{"$lt": []any{mh.innerPage, totalPagesExpr}},
				mh.innerPage + 1,
				mh.innerPage,
			}},
			"prev_page": bson.M{"$cond": []any{
				bson.M{"$gt": []any{mh.innerPage, 1}},
				mh.innerPage - 1,
				1,
			}},
		},
	}})

	if len(mh.sort) > 0 {
		pipeline = append(pipeline, bson.M{"$sort": mh.sort})
	}

	mh.aggregateQuery = pipeline
	return mh
}

func (mh *MongoDBHandler) Limit(limit int) *MongoDBHandler {
	mh.limit = limit
	return mh
}

func toJsonBytes(data any) (string, error) {
	jsonData, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	return string(jsonData), nil
}

func (mh *MongoDBHandler) appendTimestamps(data any, operation string) any {
	if !mh.useTimestamps {
		return data
	}
	addOrUpdateTimestamps := func(itemMap map[string]any) {
		if operation == "insert" {
			if _, exists := itemMap["created_at"]; !exists {
				itemMap["created_at"] = mh.timeNow
			}
		}
		if operation == "insert" || operation == "update" {
			itemMap["updated_at"] = mh.timeNow
		}
	}
	switch d := data.(type) {
	case []any:
		for i, item := range d {
			if itemMap, ok := item.(map[string]any); ok {
				addOrUpdateTimestamps(itemMap)
				d[i] = itemMap
			}
		}
	case []map[string]any:
		for i, itemMap := range d {
			addOrUpdateTimestamps(itemMap)
			d[i] = itemMap
		}
	case map[string]any:
		addOrUpdateTimestamps(d)
	}
	return data
}

func (mh *MongoDBHandler) appendTimestampForCreatedAt(data map[string]any) map[string]any {
	if mh.useTimestamps {
		jsonBytes, err := toJsonBytes(data)
		if err != nil {
			return data
		}
		hm := linkedhashmap.New()
		_ = hm.FromJSON([]byte(jsonBytes))
		hm.Put("created_at", mh.timeNow)
		hm.Put("updated_at", mh.timeNow)
		reEncodedBytes, _ := hm.ToJSON()
		if result, err := ConvertJsonToMap(string(reEncodedBytes)); err == nil {
			return result
		}
	}
	return data
}

func chunkInterfaceSlice(slice []any, chunkSize int) [][]any {
	var chunks [][]any
	for i := 0; i < len(slice); i += chunkSize {
		end := i + chunkSize
		if end > len(slice) {
			end = len(slice)
		}
		chunks = append(chunks, slice[i:end])
	}
	return chunks
}

func calculateBatchSize(totalRecords int, percentage float64) int {
	batchSize := int(float64(totalRecords) * percentage / 100.0)
	return batchSize
}

func countRecords(data any) int {
	switch d := data.(type) {
	case []map[string]any:
		return len(d)
	case map[string]any:
		return 1
	case []any:
		return len(d)
	default:
		return 0
	}
}

// InsertTimeout is the time a whole insert may take, across all batches.
const InsertTimeout = 60 * time.Second

const (
	insertBatchSize   = 300
	insertConcurrency = 8 // leaves room in the connection pool for other requests
	maxPerPage        = 300
)

// insertDocuments checks everything up front, so that a bad element cannot
// leave the elements before it inserted.
func insertDocuments(data any) ([]any, error) {
	switch d := data.(type) {
	case map[string]any:
		if d != nil {
			return []any{d}, nil
		}
	case []map[string]any:
		documents := make([]any, len(d))
		for i, item := range d {
			documents[i] = item
		}
		return insertDocuments(documents)
	case []any:
		for i, item := range d {
			if document, ok := item.(map[string]any); !ok || document == nil {
				return nil, fmt.Errorf("element %d is not an object, nothing was inserted", i)
			}
		}
		return d, nil
	}
	return nil, errors.New("unsupported data type")
}

func (mh *MongoDBHandler) Insert(data any) (MongoOperationsResult, MongoError) {
	documents, err := insertDocuments(data)
	if err != nil {
		return MongoOperationsResult{}, mh.newMongoError(400, err.Error())
	}
	if err := mh.getConnection(); err.Error != "" {
		return MongoOperationsResult{}, err
	}
	mh.appendTimestamps(documents, "insert")

	ctx, cancel := context.WithTimeout(context.Background(), InsertTimeout)
	defer cancel()

	inserted, err := mh.insertBatches(ctx, documents)
	if err != nil {
		message := err.Error()
		if len(documents) > 1 {
			// after a lost connection the server may have stored more than it confirmed
			quantity := ""
			if mongo.IsTimeout(err) || mongo.IsNetworkError(err) {
				quantity = "at least "
			}
			message = fmt.Sprintf("%s%d of %d documents were inserted: %s", quantity, inserted, len(documents), message)
		}
		return MongoOperationsResult{}, mh.newMongoError(500, message)
	}

	if len(documents) == 1 {
		return mh.newMongoOperations(200, true, "insert", "Insert performed."), MongoError{}
	}
	return mh.newMongoOperations(200, true, "insert", "All inserts performed."), MongoError{}
}

// insertBatches returns how many documents are known to be stored. After the
// first failure no further batches are started; running ones finish.
func (mh *MongoDBHandler) insertBatches(ctx context.Context, documents []any) (int64, error) {
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		inserted int64
		firstErr error
	)
	failed := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return firstErr != nil
	}

	slots := make(chan struct{}, insertConcurrency)
	for _, batch := range chunkInterfaceSlice(documents, insertBatchSize) {
		slots <- struct{}{}
		if failed() {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			result, err := mh.collection.InsertMany(ctx, batch)

			mu.Lock()
			defer mu.Unlock()
			if result != nil {
				inserted += int64(len(result.InsertedIDs))
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}()
	}
	wg.Wait()
	return inserted, firstErr
}

func (mh *MongoDBHandler) DropDatabase(dbName string) MongoError {
	if mh.client == nil {
		if err := mh.getConnection(); err.Error != "" {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dbs, err := mh.client.ListDatabaseNames(ctx, bson.M{})
	if err != nil {
		return mh.newMongoError(500, "Unable to list databases. Error: "+err.Error())
	}
	dbExists := false
	for _, db := range dbs {
		if db == dbName {
			dbExists = true
			break
		}
	}
	if !dbExists {
		return mh.newMongoError(404, "Database not found: "+dbName)
	}
	if err = mh.client.Database(dbName).Drop(ctx); err != nil {
		return mh.newMongoError(500, "Unable to drop database: "+dbName+". Error: "+err.Error())
	}
	return MongoError{}
}

func (mh *MongoDBHandler) DropTable(dbName string, collectionName string) MongoError {
	if mh.client == nil {
		if err := mh.getConnection(); err.Error != "" {
			return err
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	databases, databasesErr := mh.ListDatabases()
	if databasesErr.Error != "" {
		return mh.newMongoError(500, fmt.Sprintf("Unable to retrieve database list: %s", databasesErr.Error))
	}

	dbExists := slices.Contains(databases.Databases, dbName)
	if !dbExists {
		return mh.newMongoError(404, fmt.Sprintf("Database not found: %s", dbName))
	}

	mh.db = mh.client.Database(dbName)
	tables, tablesErr := mh.ListCollections(dbName)
	if tablesErr.Error != "" {
		return mh.newMongoError(500, fmt.Sprintf("Unable to list collections: %s", tablesErr.Error))
	}

	if !slices.Contains(tables.Tables, collectionName) {
		return mh.newMongoError(404, fmt.Sprintf("Table/collection %s not found in database %s", collectionName, dbName))
	}

	mh.collection = mh.db.Collection(collectionName)
	if err := mh.collection.Drop(ctx); err != nil {
		return mh.newMongoError(500, fmt.Sprintf("Unable to drop collection %s: %s", collectionName, err.Error()))
	}

	return MongoError{}
}

func (mh *MongoDBHandler) TotalCount() (int64, error) {
	if mh.collection == nil {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	countOptions := options.Count().SetCollation(&options.Collation{
		Locale:   "en",
		Strength: 2,
	})
	totalCount, err := mh.collection.CountDocuments(ctx, mh.query, countOptions)
	if err != nil {
		return 0, err
	}
	return totalCount, nil
}

func (mh *MongoDBHandler) AndAll(queryInput [][]any) *MongoDBHandler {
	for _, item := range queryInput {
		if len(item) < 3 {
			mh.rejectFilter(fmt.Errorf("invalid condition %v", item))
			continue
		}
		field, ok1 := item[0].(string)
		operator, ok2 := item[1].(string)
		if !ok1 || !ok2 {
			mh.rejectFilter(fmt.Errorf("invalid condition %v", item))
			continue
		}
		mh.Where(field, operator, item[2])
	}
	return mh
}

func (mh *MongoDBHandler) OrAll(queryInput [][]any) *MongoDBHandler {
	for _, item := range queryInput {
		if len(item) < 3 {
			mh.rejectFilter(fmt.Errorf("invalid condition %v", item))
			continue
		}
		field, ok1 := item[0].(string)
		operator, ok2 := item[1].(string)
		if !ok1 || !ok2 {
			mh.rejectFilter(fmt.Errorf("invalid condition %v", item))
			continue
		}
		mh.OrWhere(field, operator, item[2])
	}
	return mh
}

func (mh *MongoDBHandler) SortAll(sortInput [][]any) *MongoDBHandler {
	for _, item := range sortInput {
		if len(item) >= 2 {
			field, ok1 := item[0].(string)
			order, ok2 := item[1].(string)
			if ok1 && ok2 {
				mh.SortBy(field, order)
			}
		}
	}
	return mh
}

func (mh *MongoDBHandler) GroupAll(groupInput string) *MongoDBHandler {
	if groupInput != "" {
		mh.GroupBy(groupInput)
	}
	return mh
}

func (mh *MongoDBHandler) ExecuteRaw(rawJSON string, asPipeline bool) (MongoResults, MongoError) {
	if err := mh.getConnection(); err.Error != "" {
		return MongoResults{}, err
	}

	var payload any
	if err := bson.UnmarshalExtJSON([]byte(rawJSON), true, &payload); err != nil {
		return MongoResults{}, mh.newMongoError(400, fmt.Sprintf("Invalid JSON: %s", err))
	}

	findOpts := options.Find().
		SetLimit(int64(mh.perPage)).
		SetSkip(int64((mh.page - 1) * mh.perPage))
	if len(mh.sort) > 0 {
		findOpts.SetSort(mh.sort)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		cur      *mongo.Cursor
		err      error
		filter   any
		docs     []map[string]any
		pipeline []any
	)

	if asPipeline {
		switch arr := payload.(type) {
		case []any:
			pipeline = append([]any{}, arr...)
		case primitive.A:
			pipeline = make([]any, len(arr))
			copy(pipeline, arr)
		default:
			return MongoResults{}, mh.newMongoError(400, "For aggregation, JSON must be an array")
		}

		if len(mh.sort) > 0 {
			pipeline = append(pipeline, bson.M{"$sort": mh.sort})
		}

		if mh.page < 1 {
			mh.page = 1
		}

		pipeline = append(pipeline,
			bson.M{"$skip": int64((mh.page - 1) * mh.perPage)},
			bson.M{"$limit": int64(mh.perPage)},
		)

		cur, err = mh.collection.Aggregate(ctx, pipeline)
	} else {
		switch f := payload.(type) {
		case bson.M, primitive.D, map[string]any:
			filter = f
		default:
			return MongoResults{}, mh.newMongoError(400, "For find, JSON must be an object")
		}
		cur, err = mh.collection.Find(ctx, filter, findOpts)
	}

	if err != nil {
		return MongoResults{}, mh.newMongoError(500, err.Error())
	}

	defer func(cur *mongo.Cursor, ctx context.Context) {
		err := cur.Close(ctx)
		if err != nil {
			mh.logger.Println(err.Error())
		}
	}(cur, ctx)

	for cur.Next(ctx) {
		var doc map[string]any
		if err := cur.Decode(&doc); err != nil {
			return MongoResults{}, mh.newMongoError(500, err.Error())
		}
		docs = append(docs, doc)
	}
	if err = cur.Err(); err != nil {
		return MongoResults{}, mh.newMongoError(500, err.Error())
	}

	var total int64
	if asPipeline {
		countPipeline := []any{}
		if len(pipeline) > 0 {
			for _, stage := range pipeline {
				if m, ok := stage.(bson.M); ok {
					if _, hasSkip := m["$skip"]; hasSkip {
						break
					}
					if _, hasLimit := m["$limit"]; hasLimit {
						break
					}
				}
				countPipeline = append(countPipeline, stage)
			}
		}
		countPipeline = append(countPipeline, bson.M{"$count": "total"})
		countCur, err := mh.collection.Aggregate(ctx, countPipeline)
		if err == nil {
			defer countCur.Close(ctx)
			type countRes struct {
				Total int64 `bson:"total"`
			}
			var cr countRes
			if countCur.Next(ctx) {
				countCur.Decode(&cr)
				total = cr.Total
			}
		} else {
			total = int64(len(docs))
		}
	} else {
		total, err = mh.collection.CountDocuments(ctx, filter)
		if err != nil {
			return MongoResults{}, mh.newMongoError(500, err.Error())
		}
	}

	var buf bytes.Buffer
	var compactQ string
	if err := json.Compact(&buf, []byte(rawJSON)); err != nil {
		compactQ = strings.TrimSpace(rawJSON)
	} else {
		compactQ = buf.String()
	}

	totalPages := int((total + int64(mh.perPage) - 1) / int64(mh.perPage))
	return MongoResults{
		Status:   true,
		Code:     200,
		Database: mh.dbName,
		Table:    mh.tableName,
		Count:    total,
		Results:  docs,
		Pagination: MongoResultPagination{
			TotalPages:  totalPages,
			CurrentPage: mh.page,
			NextPage:    minInt(totalPages, mh.page+1),
			PrevPage:    maxInt(1, mh.page-1),
			LastPage:    totalPages,
			PerPage:     mh.perPage,
		},
		Query: compactQ,
	}, MongoError{}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (mh *MongoDBHandler) Find() (MongoResults, MongoError) {
	if mh.filterErr != nil {
		return MongoResults{}, mh.newMongoError(400, mh.filterErr.Error())
	}
	if mh.client == nil {
		if err := mh.getConnection(); err.Error != "" {
			return MongoResults{}, err
		}
	}

	if mh.page < 1 {
		mh.page = 1
	}
	if mh.perPage <= 0 {
		mh.perPage = 10
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if len(mh.aggregateQuery) == 0 {
		opts := options.Find().
			SetCollation(&options.Collation{Locale: "en", Strength: 2}).
			SetSkip(int64((mh.page - 1) * mh.perPage)).
			SetLimit(int64(mh.perPage))
		if len(mh.sort) > 0 {
			opts.SetSort(mh.sort)
		}

		resultsCh := make(chan []map[string]any, 1)
		errCh := make(chan error, 1)

		go func() {
			cur, err := mh.collection.Find(ctx, mh.query, opts)
			if err != nil {
				errCh <- err
				return
			}
			defer func(cur *mongo.Cursor, ctx context.Context) {
				err := cur.Close(ctx)
				if err != nil {
					mh.logger.Println(err.Error())
				}
			}(cur, ctx)

			var docs []map[string]any
			for cur.Next(ctx) {
				var doc map[string]any
				if err := cur.Decode(&doc); err != nil {
					errCh <- err
					return
				}
				docs = append(docs, doc)
			}
			if err := cur.Err(); err != nil {
				errCh <- err
				return
			}
			resultsCh <- docs
		}()

		select {
		case err := <-errCh:
			return MongoResults{}, mh.newMongoError(500, err.Error())
		case <-ctx.Done():
			return MongoResults{}, mh.newMongoError(500, "Timeout while fetching results")
		case docs := <-resultsCh:
			totalCount, err := mh.TotalCount()
			if err != nil {
				return MongoResults{}, mh.newMongoError(500, err.Error())
			}
			totalPages := (int(totalCount) + mh.perPage - 1) / mh.perPage
			prev, next := 1, 1
			if mh.page > 1 {
				prev = mh.page - 1
			}
			if mh.page < totalPages {
				next = mh.page + 1
			}
			q, _ := mh.Query()

			return MongoResults{
				Status:   true,
				Code:     200,
				Database: mh.dbName,
				Table:    mh.tableName,
				Count:    totalCount,
				Results:  docs,
				Pagination: MongoResultPagination{
					TotalPages:  totalPages,
					CurrentPage: mh.page,
					NextPage:    next,
					PrevPage:    prev,
					LastPage:    totalPages,
					PerPage:     mh.perPage,
				},
				Query: q,
			}, MongoError{}
		}
	}

	countPipe := []bson.M{}
	if len(mh.query) > 0 {
		countPipe = append(countPipe, bson.M{"$match": mh.query})
	}

	groupStage := mh.aggregateQuery[0].(bson.M)

	for _, stage := range mh.aggregateQuery {
		if m, ok := stage.(bson.M); ok {
			if _, hasGroup := m["$group"]; hasGroup {
				groupStage = m
				break
			}
		}
	}
	countPipe = append(countPipe, groupStage, bson.M{"$count": "total"})

	type countResult struct {
		Total int64 `bson:"total"`
	}
	cntCh := make(chan countResult, 1)
	errCh := make(chan error, 2)

	go func() {
		cur, err := mh.collection.Aggregate(ctx, countPipe)
		if err != nil {
			errCh <- err
			return
		}
		defer func(cur *mongo.Cursor, ctx context.Context) {
			err := cur.Close(ctx)
			if err != nil {
				errCh <- err
			}
		}(cur, ctx)

		var cr countResult
		cr.Total = 0
		if cur.Next(ctx) {
			if err := cur.Decode(&cr); err != nil {
				errCh <- err
				return
			}
		}
		cntCh <- cr
	}()

	dataCh := make(chan []map[string]any, 1)
	go func() {
		cur, err := mh.collection.Aggregate(ctx, mh.aggregateQuery)
		if err != nil {
			errCh <- err
			return
		}
		defer func(cur *mongo.Cursor, ctx context.Context) {
			err := cur.Close(ctx)
			if err != nil {
				errCh <- err
			}
		}(cur, ctx)

		var buckets []map[string]any
		for cur.Next(ctx) {
			var b map[string]any
			if err := cur.Decode(&b); err != nil {
				errCh <- err
				return
			}
			buckets = append(buckets, b)
		}
		dataCh <- buckets
	}()

	var (
		cntRes countResult
		data   []map[string]any
	)
	for i := 0; i < 2; i++ {
		select {
		case err := <-errCh:
			return MongoResults{}, mh.newMongoError(500, err.Error())
		case cr := <-cntCh:
			cntRes = cr
		case buckets := <-dataCh:
			data = buckets
		case <-ctx.Done():
			return MongoResults{}, mh.newMongoError(500, "Timeout while aggregating")
		}
	}

	totalGroups := cntRes.Total
	totalPages := int((totalGroups + int64(mh.perPage) - 1) / int64(mh.perPage))
	prev, next := 1, 1
	if mh.page > 1 {
		prev = mh.page - 1
	}
	if mh.page < totalPages {
		next = mh.page + 1
	}

	q, _ := mh.Query()

	return MongoResults{
		Status:   true,
		Code:     200,
		Database: mh.dbName,
		Table:    mh.tableName,
		Count:    totalGroups,
		Results:  data,
		Pagination: MongoResultPagination{
			TotalPages:  totalPages,
			CurrentPage: mh.page,
			NextPage:    next,
			PrevPage:    prev,
			LastPage:    totalPages,
			PerPage:     mh.perPage,
		},
		Query: q,
	}, MongoError{}
}

func (mh *MongoDBHandler) Update(data any) (MongoOperationsResult, MongoError) {
	if err := mh.checkWriteFilter(); err != nil {
		return MongoOperationsResult{}, mh.newMongoError(400, err.Error())
	}
	if mh.client == nil {
		if err := mh.getConnection(); err.Error != "" {
			return MongoOperationsResult{}, err
		}
	}
	if mh.useTimestamps {
		data = mh.appendTimestamps(data, "update")
	}
	update := bson.M{"$set": data}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	opts := options.Update().SetCollation(&options.Collation{
		Locale:   "en",
		Strength: 2,
	})
	_, err := mh.collection.UpdateMany(ctx, mh.query, update, opts)
	if err != nil {
		return MongoOperationsResult{}, mh.newMongoError(500, err.Error())
	}
	return mh.newMongoOperations(200, true, "update", "Update performed"), MongoError{}
}

func (mh *MongoDBHandler) newMongoOperations(code int, status bool, operation string, message string) MongoOperationsResult {
	query, _ := mh.Query()
	return MongoOperationsResult{
		Status:    status,
		Code:      code,
		Database:  mh.dbName,
		Table:     mh.tableName,
		Operation: operation,
		Message:   message,
		Query:     query,
	}
}

func (mh *MongoDBHandler) UpdateByID(recordId string, data any) (MongoOperationsResult, MongoError) {
	if mh.client == nil {
		if err := mh.getConnection(); err.Error != "" {
			return MongoOperationsResult{}, err
		}
	}
	dataMap, ok := data.(map[string]any)
	if !ok {
		return MongoOperationsResult{}, mh.newMongoError(400, "data must be a map[string]any")
	}
	update := bson.M{"$set": dataMap}
	if mh.useTimestamps {
		toJsonString, _ := ConvertMapToJsonOrdered(dataMap)
		update = bson.M{"$set": AppendUpdatedAtToJson(toJsonString)}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var filter bson.M
	findRecord, findRecordErr := mh.FindById(recordId)
	if findRecordErr.Error != "" {
		return MongoOperationsResult{}, findRecordErr
	}
	if findRecord.IdType == "mongo" {
		objID, err := primitive.ObjectIDFromHex(recordId)
		if err != nil {
			return MongoOperationsResult{}, mh.newMongoError(500, "Unable to convert string to Mongo ID: "+err.Error())
		}
		filter = bson.M{"_id": objID}
	} else {
		filter = bson.M{"_id": recordId}
	}
	_, err := mh.collection.UpdateOne(ctx, filter, update)
	if err != nil {
		return MongoOperationsResult{}, mh.newMongoError(500, err.Error())
	}
	return mh.newMongoOperations(200, true, "updateById", "Update performed"), MongoError{}
}

func (mh *MongoDBHandler) FindById(recordId string) (SingleMongoResult, MongoError) {
	if mh.client == nil {
		if err := mh.getConnection(); err.Error != "" {
			return SingleMongoResult{}, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var filter bson.M
	var result bson.M
	var err error

	if objID, errObj := primitive.ObjectIDFromHex(recordId); errObj == nil {
		filter = bson.M{"_id": objID}
		err = mh.collection.FindOne(ctx, filter).Decode(&result)
		if err == nil {
			resultMap := make(map[string]any)
			for k, v := range result {
				if k == "_id" {
					resultMap["id"] = convertMongoID(v)
				} else {
					resultMap[k] = v
				}
			}
			return SingleMongoResult{
				Status:   true,
				Code:     200,
				IdType:   "mongo",
				Database: mh.dbName,
				Table:    mh.tableName,
				Result:   resultMap,
			}, MongoError{}
		}
	}

	filter = bson.M{"_id": recordId}
	err = mh.collection.FindOne(ctx, filter).Decode(&result)
	if err != nil {
		return SingleMongoResult{}, mh.newMongoError(404, "Record not found!")
	}
	resultMap := make(map[string]any)
	for k, v := range result {
		if k == "_id" {
			resultMap["id"] = convertMongoID(v)
		} else {
			resultMap[k] = v
		}
	}
	return SingleMongoResult{
		Status:   true,
		Code:     200,
		IdType:   "string",
		Database: mh.dbName,
		Table:    mh.tableName,
		Result:   resultMap,
	}, MongoError{}
}

func (mh *MongoDBHandler) DeleteById(recordId string) (MongoOperationsResult, MongoError) {
	if mh.client == nil {
		if err := mh.getConnection(); err.Error != "" {
			return MongoOperationsResult{}, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var filter bson.M
	findRecord, findRecordErr := mh.FindById(recordId)
	if findRecordErr.Error != "" {
		return MongoOperationsResult{}, findRecordErr
	}
	if findRecord.IdType == "mongo" {
		objID, err := primitive.ObjectIDFromHex(recordId)
		if err != nil {
			return MongoOperationsResult{}, mh.newMongoError(500, "Unable to convert string to Mongo ID: "+err.Error())
		}
		filter = bson.M{"_id": objID}
	} else {
		filter = bson.M{"_id": recordId}
	}
	_, err := mh.collection.DeleteOne(ctx, filter)
	if err != nil {
		return MongoOperationsResult{}, mh.newMongoError(500, err.Error())
	}
	return mh.newMongoOperations(200, true, "deleteById", "Delete operation performed."), MongoError{}
}

func (mh *MongoDBHandler) Delete() (MongoOperationsResult, MongoError) {
	if err := mh.checkWriteFilter(); err != nil {
		return MongoOperationsResult{}, mh.newMongoError(400, err.Error())
	}
	if mh.client == nil {
		if err := mh.getConnection(); err.Error != "" {
			return MongoOperationsResult{}, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	opts := options.Delete().SetCollation(&options.Collation{
		Locale:   "en",
		Strength: 2,
	})
	_, err := mh.collection.DeleteMany(ctx, mh.query, opts)
	if err != nil {
		return mh.newMongoOperations(500, false, "delete", "Error deleting: "+err.Error()), MongoError{}
	}
	return mh.newMongoOperations(200, true, "delete", "Document(s) deleted"), MongoError{}
}

func (mh *MongoDBHandler) Query() (string, error) {
	if len(mh.aggregateQuery) > 0 {
		jsonData, err := json.Marshal(mh.aggregateQuery)
		if err != nil {
			return "", err
		}
		return string(jsonData), nil
	} else if len(mh.query) > 0 {
		jsonData, err := json.Marshal(mh.query)
		if err != nil {
			return "", err
		}
		return string(jsonData), nil
	}
	return "", errors.New("no query provided")
}

func (mh *MongoDBHandler) ListDatabases() (MongoDatabaseListResult, MongoError) {
	if mh.client == nil {
		if err := mh.getConnection(); err.Error != "" {
			return MongoDatabaseListResult{}, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	databases, err := mh.client.ListDatabaseNames(ctx, bson.D{})
	if err != nil {
		return MongoDatabaseListResult{}, mh.newMongoError(500, err.Error())
	}
	if len(databases) < 1 {
		return MongoDatabaseListResult{}, mh.newMongoError(404, "No databases found for this server.")
	}
	return MongoDatabaseListResult{
		Status:    true,
		Code:      200,
		Databases: databases,
	}, MongoError{}
}

func (mh *MongoDBHandler) ListCollections(dbName string) (MongoTablesListResult, MongoError) {
	if mh.client == nil {
		if err := mh.getConnection(); err.Error != "" {
			return MongoTablesListResult{}, err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	collections, err := mh.client.Database(dbName).ListCollectionNames(ctx, bson.M{})
	if err != nil {
		return MongoTablesListResult{}, mh.newMongoError(500, "Unable to list collections in database: "+dbName+". Error: "+err.Error())
	}
	if len(collections) < 1 {
		return MongoTablesListResult{}, mh.newMongoError(200, "No collections found in the database.")
	}
	return MongoTablesListResult{
		Status:   true,
		Code:     200,
		Database: dbName,
		Tables:   collections,
	}, MongoError{}
}

func (mh *MongoDBHandler) Count() (CountMongoResult, MongoError) {
	if mh.filterErr != nil {
		return CountMongoResult{}, mh.newMongoError(400, mh.filterErr.Error())
	}
	if mh.client == nil {
		if err := mh.getConnection(); err.Error != "" {
			return CountMongoResult{}, err
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if len(mh.aggregateQuery) == 0 {
		count, err := mh.collection.CountDocuments(ctx, mh.query)
		if err != nil {
			return CountMongoResult{}, mh.newMongoError(500, err.Error())
		}
		q, _ := mh.Query()

		return CountMongoResult{
			Status:   true,
			Code:     200,
			Database: mh.dbName,
			Table:    mh.tableName,
			Count:    count,
			Message:  "Documents have been counted based on filters.",
			Query:    q,
		}, MongoError{}
	}

	var countPipe []bson.M
	if len(mh.query) > 0 {
		countPipe = append(countPipe, bson.M{"$match": mh.query})
	}

	for _, stage := range mh.aggregateQuery {
		m, ok := stage.(bson.M)
		if !ok {
			continue
		}
		if _, isSkip := m["$skip"]; isSkip {
			continue
		}
		if _, isLimit := m["$limit"]; isLimit {
			continue
		}
		if _, isSort := m["$sort"]; isSort {
			continue
		}
		countPipe = append(countPipe, m)
	}

	countPipe = append(countPipe, bson.M{"$count": "total"})

	cursor, err := mh.collection.Aggregate(ctx, countPipe)
	if err != nil {
		return CountMongoResult{}, mh.newMongoError(500, err.Error())
	}
	defer func(cur *mongo.Cursor) {
		if err := cur.Close(ctx); err != nil {
			mh.logger.Println(err.Error())
		}
	}(cursor)

	type countResult struct {
		Total int64 `bson:"total"`
	}
	var cr countResult
	if cursor.Next(ctx) {
		if err := cursor.Decode(&cr); err != nil {
			return CountMongoResult{}, mh.newMongoError(500, err.Error())
		}
	}

	if err := cursor.Err(); err != nil {
		return CountMongoResult{}, mh.newMongoError(500, err.Error())
	}

	pipeJSON, err := json.Marshal(countPipe)
	if err != nil {
		return CountMongoResult{}, mh.newMongoError(500, err.Error())
	}

	return CountMongoResult{
		Status:   true,
		Code:     200,
		Database: mh.dbName,
		Table:    mh.tableName,
		Count:    cr.Total,
		Message:  "Documents have been counted based on aggregation filters.",
		Query:    string(pipeJSON),
	}, MongoError{}
}

func (mh *MongoDBHandler) ResetQuery() *MongoDBHandler {
	mh.aggregateQuery = []any{}
	mh.query = make(map[string]any)
	mh.multipleWheres = false
	mh.filterErr = nil
	return mh
}

func (mh *MongoDBHandler) ResetSort() *MongoDBHandler {
	mh.sort = []primitive.E{}
	return mh
}

func (mh *MongoDBHandler) ResetState() *MongoDBHandler {
	mh.query = make(map[string]any)
	mh.sort = []primitive.E{}
	return mh
}

func (mh *MongoDBHandler) newMongoError(code int, errMsg string) MongoError {
	queryStr, _ := mh.Query()
	return MongoError{
		Status:   false,
		Code:     code,
		Database: mh.dbName,
		Table:    mh.tableName,
		Error:    errMsg,
		Query:    queryStr,
	}
}

// older implementation for Find
// I left it here just in case I ever need to do stuff with it
// Find executes either a simple find query or an aggregate pipeline (if built) and applies pagination.
// keeping it here as the next approach could be buggyg
//func (mh *MongoDBHandler) Find() (MongoResults, MongoError) {
//	if mh.client == nil {
//		if err := mh.getConnection(); err.Error != "" {
//			return MongoResults{}, err
//		}
//	}
//
//	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
//	defer cancel()
//
//	// Validate pagination parameters.
//	if mh.page < 1 {
//		mh.page = 1
//	}
//	if mh.perPage <= 0 {
//		mh.perPage = 10
//	}
//
//	opts := options.Find().SetCollation(&options.Collation{
//		Locale:   "en",
//		Strength: 2,
//	})
//	if len(mh.sort) > 0 {
//		opts.SetSort(mh.sort)
//	}
//	opts.SetLimit(int64(mh.perPage))
//	opts.SetSkip(int64((mh.page - 1) * mh.perPage))
//
//	resultsChan := make(chan []map[string]any, 1)
//	errChan := make(chan error, 1)
//
//	go func() {
//		var cur *mongo.Cursor
//		var err error
//		if len(mh.aggregateQuery) > 0 {
//			mh.logger.Println("Running aggregate query...")
//			cur, err = mh.collection.Aggregate(ctx, mh.aggregateQuery)
//		} else {
//			mh.logger.Println("Running filter query...")
//			cur, err = mh.collection.Find(ctx, mh.query, opts)
//		}
//		if err != nil {
//			errChan <- err
//			return
//		}
//		defer func(cur *mongo.Cursor, ctx context.Context) {
//			err := cur.Close(ctx)
//			if err != nil {
//				mh.logger.Println("Error closing cursor")
//			}
//		}(cur, ctx)
//
//		var results []map[string]any
//		for cur.Next(ctx) {
//			var result map[string]any
//			if err := cur.Decode(&result); err != nil {
//				errChan <- err
//				return
//			}
//			results = append(results, result)
//		}
//		if err := cur.Err(); err != nil {
//			errChan <- err
//			return
//		}
//		resultsChan <- results
//	}()
//
//	select {
//	case err := <-errChan:
//		return MongoResults{}, mh.newMongoError(500, err.Error())
//	case <-time.After(5 * time.Second):
//		return MongoResults{}, mh.newMongoError(500, "Timeout while fetching results")
//	case results := <-resultsChan:
//		totalCount, err := mh.TotalCount()
//		if err != nil {
//			return MongoResults{}, mh.newMongoError(500, err.Error())
//		}
//		totalPages := (int(totalCount) + mh.perPage - 1) / mh.perPage
//		currentPage := mh.page
//		prevPage := 1
//		nextPage := 1
//		if currentPage > 1 {
//			prevPage = currentPage - 1
//		}
//		if currentPage < totalPages {
//			nextPage = currentPage + 1
//		}
//		plainQuery, _ := mh.Query()
//		return MongoResults{
//			Status:   true,
//			Code:     200,
//			Database: mh.dbName,
//			Table:    mh.tableName,
//			Count:    totalCount,
//			Results:  results,
//			Pagination: MongoResultPagination{
//				TotalPages:  totalPages,
//				CurrentPage: currentPage,
//				NextPage:    nextPage,
//				PrevPage:    prevPage,
//				LastPage:    totalPages,
//				PerPage:     mh.perPage,
//			},
//			Query: plainQuery,
//		}, MongoError{}
//	}
//}
