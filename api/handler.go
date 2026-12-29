package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"

	"github.com/alexanderthegreat96/mongo-db-api-go/driver"
	"github.com/gin-gonic/gin"
)

// Handler holds the HTTP handlers. Methods must not use mongoDb directly: each
// request works on its own session, see driver.NewSession.
type Handler struct {
	mongoDb *driver.MongoDBHandler
}

func NewHandler(mongoDb *driver.MongoDBHandler) *Handler {
	return &Handler{mongoDb: mongoDb}
}

// ListDatabases lists all databases on the server.
func (h *Handler) ListDatabases(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	databases, databasesErr := mongoDb.ListDatabases()

	if databasesErr.Error != "" {
		c.JSON(databasesErr.Code, GenericErrorResponse{
			Code:   databasesErr.Code,
			Status: databasesErr.Status,
			Error:  databasesErr.Error,
		})
	} else {
		c.JSON(databases.Code, DatabaseListResponse{
			Status:    true,
			Databases: databases.Databases,
		})
	}
}

// DeleteDatabase deletes a database.
func (h *Handler) DeleteDatabase(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	dbName := c.Param("db_name")
	unableToWipeDbErr := mongoDb.DropDatabase(dbName)
	if unableToWipeDbErr.Error != "" {
		c.JSON(unableToWipeDbErr.Code, GenericErrorResponse{
			Code:     unableToWipeDbErr.Code,
			Status:   unableToWipeDbErr.Status,
			Database: unableToWipeDbErr.Database,
			Error:    unableToWipeDbErr.Error,
		})
	} else {
		c.JSON(http.StatusOK, DeleteDatabaseSuccessResponse{
			Status:  true,
			Message: "Database: " + dbName + " has been deleted!",
		})
	}
}

// ListTables lists all tables / collections in a database.
func (h *Handler) ListTables(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	dbName := c.Param("db_name")
	tablesInDatabase, tablesInDatabaseErr := mongoDb.ListCollections(dbName)
	if tablesInDatabaseErr.Error != "" {
		c.JSON(tablesInDatabaseErr.Code, GenericErrorResponse{
			Code:     tablesInDatabaseErr.Code,
			Status:   tablesInDatabaseErr.Status,
			Database: tablesInDatabaseErr.Database,
			Error:    tablesInDatabaseErr.Error,
		})
	} else {
		c.JSON(tablesInDatabase.Code, TablesInDatabaseResponse{
			Status: tablesInDatabase.Status,
			Tables: tablesInDatabase.Tables,
		})
	}
}

// DeleteTable deletes a collection inside a database.
func (h *Handler) DeleteTable(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	dbName := c.Param("db_name")
	tableName := c.Param("table_name")

	wipeTableErr := mongoDb.DropTable(dbName, tableName)
	if wipeTableErr.Error != "" {
		c.JSON(wipeTableErr.Code, GenericErrorResponse{
			Code:     wipeTableErr.Code,
			Status:   wipeTableErr.Status,
			Database: wipeTableErr.Database,
			Table:    wipeTableErr.Table,
			Error:    wipeTableErr.Error,
		})
	} else {
		c.JSON(http.StatusOK, WipeTableInDatabaseResponse{
			Status:  true,
			Message: "Table / collection: " + tableName + ", dropped!",
		})
	}
}

// Select retrieves documents with filtering, sorting, grouping and pagination.
func (h *Handler) Select(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	dbName := c.Param("db_name")
	tableName := c.Param("table_name")
	page := 1
	if c.Query("page") != "" {
		pageNumber, pageNumberErr := strconv.Atoi(c.Query("page"))
		if pageNumberErr != nil {
			log.Printf("Issue converting page number to int: %s", pageNumberErr.Error())
		} else {
			page = pageNumber
		}
	}

	perPage := 10
	if c.Query("per_page") != "" {
		perPageNumber, perPageNumberErr := strconv.Atoi(c.Query("per_page"))
		if perPageNumberErr != nil {
			log.Printf("Issue converting page number to int: %s", perPageNumberErr.Error())
		} else {
			perPage = perPageNumber
		}
	}

	// used for paginating aggregates
	innerPage := 1
	if c.Query("inner_page") != "" {
		innerPageNumber, innerPageNumberErr := strconv.Atoi(c.Query("inner_page"))
		if innerPageNumberErr != nil {
			log.Printf("Issue converting page number to int: %s", innerPageNumberErr.Error())
		} else {
			innerPage = innerPageNumber
		}
	}

	innerPerPage := 10
	if c.Query("inner_per_page") != "" {
		innerPerPageNumber, innerPerPageNumberErr := strconv.Atoi(c.Query("inner_per_page"))
		if innerPerPageNumberErr != nil {
			log.Printf("Issue converting page number to int: %s", innerPerPageNumberErr.Error())
		} else {
			innerPerPage = innerPerPageNumber
		}
	}

	// if group by is present
	// allow the usage of innerPerPage

	var sort [][]any
	group := ""

	if c.Query("sort") != "" {
		sort = driver.ParseSort(c.Query("sort"))
	}

	if c.Query("group_by") != "" {
		group = c.Query("group_by")
	}

	andQuery, orQuery, ok := parseFilters(c)
	if !ok {
		return
	}

	results, resultsErr :=
		mongoDb.
			DB(dbName).
			Table(tableName).
			Page(page).
			PerPage(perPage).
			InnerPage(innerPage).
			InnerPerPage(innerPerPage).
			AndAll(andQuery).
			OrAll(orQuery).
			SortAll(sort).
			GroupAll(group).
			Find()

	var rawQuery any
	if resultsErr.Query != "" {
		rawQuery = json.RawMessage(resultsErr.Query)
	}
	if results.Query != "" {
		rawQuery = json.RawMessage(results.Query)
	}

	if resultsErr.Error != "" {
		c.JSON(resultsErr.Code, GenericErrorResponse{
			Code:     resultsErr.Code,
			Status:   resultsErr.Status,
			Error:    resultsErr.Error,
			Database: resultsErr.Database,
			Table:    resultsErr.Table,
			Query:    rawQuery,
		})
		return
	}

	c.JSON(results.Code, SelectResultsResponse{
		Status:   results.Status,
		Code:     results.Code,
		Database: results.Database,
		Table:    results.Table,
		Count:    results.Count,
		Pagination: SelectResultsPaginationResponse{
			TotalPages:  results.Pagination.TotalPages,
			CurrentPage: results.Pagination.CurrentPage,
			NextPage:    results.Pagination.NextPage,
			PrevPage:    results.Pagination.PrevPage,
			LastPage:    results.Pagination.LastPage,
			PerPage:     results.Pagination.PerPage,
		},
		Query:   rawQuery,
		Results: results.Results,
	})
}

// GetByID retrieves a document by ID.
func (h *Handler) GetByID(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	dbName := c.Param("db_name")
	tableName := c.Param("table_name")
	mongoId := c.Param("mongo_id")

	findOne, findOneErr := mongoDb.DB(dbName).Table(tableName).FindById(mongoId)

	if findOneErr.Error != "" {
		c.JSON(findOneErr.Code, GenericErrorResponse{
			Code:     findOneErr.Code,
			Status:   findOneErr.Status,
			Error:    findOneErr.Error,
			Database: findOneErr.Database,
			Table:    findOneErr.Table,
		})
		return
	}

	c.JSON(findOne.Code, SelectSingleResultResponse{
		Status:   findOne.Status,
		Code:     findOne.Code,
		Database: findOne.Database,
		Table:    findOne.Table,
		Result:   findOne.Result,
	})
}

// Insert inserts one or more documents.
func (h *Handler) Insert(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	dbName := c.Param("db_name")
	tableName := c.Param("table_name")

	err := c.Request.ParseForm()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	payload := c.Request.Form.Get("payload")
	if payload == "" {
		c.JSON(http.StatusBadRequest, GenericErrorResponse{
			Code:     400,
			Status:   false,
			Error:    "Failed to provide data under the key 'payload'",
			Database: dbName,
			Table:    tableName,
		})
		return
	}

	convertedPayload, convertedPayloadErr := driver.ConvertJsonToData(payload)
	if convertedPayloadErr != nil {
		c.JSON(http.StatusBadRequest, GenericErrorResponse{
			Code:     400,
			Status:   false,
			Error:    convertedPayloadErr.Error(),
			Database: dbName,
			Table:    tableName,
		})
		return
	}

	insert, insertErr := mongoDb.DB(dbName).Table(tableName).Insert(convertedPayload)
	if insertErr.Error != "" {
		c.JSON(insertErr.Code, GenericErrorResponse{
			Code:     insertErr.Code,
			Status:   insertErr.Status,
			Error:    insertErr.Error,
			Database: insertErr.Database,
			Table:    insertErr.Table,
		})
		return
	}

	c.JSON(http.StatusOK, MongoOperationsResultResponse{
		Code:      insert.Code,
		Status:    insert.Status,
		Database:  insert.Database,
		Table:     insert.Table,
		Operation: insert.Operation,
		Message:   insert.Message,
	})
}

// UpdateByID updates a document by ID.
func (h *Handler) UpdateByID(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	dbName := c.Param("db_name")
	tableName := c.Param("table_name")
	mongoId := c.Param("mongo_id")

	err := c.Request.ParseForm()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	payload := c.Request.Form.Get("payload")
	if payload == "" {
		c.JSON(http.StatusBadRequest, GenericErrorResponse{
			Code:     400,
			Status:   false,
			Error:    "Failed to provide data under the key 'payload'",
			Database: dbName,
			Table:    tableName,
		})
		return
	}

	convertedPayload, convertedPayloadErr := driver.ConvertJsonToData(payload)
	if convertedPayloadErr != nil {
		c.JSON(http.StatusBadRequest, GenericErrorResponse{
			Code:     400,
			Status:   false,
			Error:    convertedPayloadErr.Error(),
			Database: dbName,
			Table:    tableName,
		})
		return
	}

	updateById, updateByIdErr := mongoDb.DB(dbName).Table(tableName).UpdateByID(mongoId, convertedPayload)

	if updateByIdErr.Error != "" {
		c.JSON(updateByIdErr.Code, GenericErrorResponse{
			Code:     updateByIdErr.Code,
			Status:   updateByIdErr.Status,
			Error:    updateByIdErr.Error,
			Database: updateByIdErr.Database,
			Table:    updateByIdErr.Table,
		})
		return
	}

	c.JSON(updateById.Code, MongoOperationsResultResponse{
		Code:      updateById.Code,
		Status:    updateById.Status,
		Database:  updateById.Database,
		Table:     updateById.Table,
		Operation: updateById.Operation,
		Message:   updateById.Message,
	})
}

// UpdateWhere updates the documents matching a filter.
func (h *Handler) UpdateWhere(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	dbName := c.Param("db_name")
	tableName := c.Param("table_name")

	err := c.Request.ParseForm()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	payload := c.Request.Form.Get("payload")
	if payload == "" {
		c.JSON(http.StatusBadRequest, GenericErrorResponse{
			Code:     400,
			Status:   false,
			Error:    "Failed to provide data under the key 'payload'",
			Database: dbName,
			Table:    tableName,
		})
		return
	}

	convertedPayload, convertedPayloadErr := driver.ConvertJsonToData(payload)
	if convertedPayloadErr != nil {
		c.JSON(http.StatusBadRequest, GenericErrorResponse{
			Code:     400,
			Status:   false,
			Error:    convertedPayloadErr.Error(),
			Database: dbName,
			Table:    tableName,
		})
		return
	}

	andQuery, orQuery, ok := parseFilters(c)
	if !ok {
		return
	}

	update, updateErr :=
		mongoDb.
			DB(dbName).
			Table(tableName).
			AndAll(andQuery).
			OrAll(orQuery).
			Update(convertedPayload)

	var rawQuery any
	if updateErr.Query != "" {
		rawQuery = json.RawMessage(updateErr.Query)
	}
	if update.Query != "" {
		rawQuery = json.RawMessage(update.Query)
	}

	if updateErr.Error != "" {
		c.JSON(updateErr.Code, GenericErrorResponse{
			Code:     updateErr.Code,
			Status:   updateErr.Status,
			Error:    updateErr.Error,
			Database: updateErr.Database,
			Table:    updateErr.Table,
			Query:    rawQuery,
		})
		return
	}

	c.JSON(update.Code, MongoOperationsResultResponse{
		Code:      update.Code,
		Status:    update.Status,
		Database:  update.Database,
		Table:     update.Table,
		Operation: update.Operation,
		Message:   update.Message,
		Query:     rawQuery,
	})
}

// DeleteByID deletes a document by ID.
func (h *Handler) DeleteByID(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	dbName := c.Param("db_name")
	tableName := c.Param("table_name")
	mongoId := c.Param("mongo_id")

	deleteById, deleteByIdErr := mongoDb.DB(dbName).Table(tableName).DeleteById(mongoId)

	if deleteByIdErr.Error != "" {
		c.JSON(deleteByIdErr.Code, GenericErrorResponse{
			Code:     deleteByIdErr.Code,
			Status:   deleteByIdErr.Status,
			Error:    deleteByIdErr.Error,
			Database: deleteByIdErr.Database,
			Table:    deleteByIdErr.Table,
		})
		return
	}

	c.JSON(deleteById.Code, MongoOperationsResultResponse{
		Code:      deleteById.Code,
		Status:    deleteById.Status,
		Database:  deleteById.Database,
		Table:     deleteById.Table,
		Operation: deleteById.Operation,
		Message:   deleteById.Message,
	})
}

// DeleteWhere deletes the documents matching a filter.
func (h *Handler) DeleteWhere(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	dbName := c.Param("db_name")
	tableName := c.Param("table_name")
	andQuery, orQuery, ok := parseFilters(c)
	if !ok {
		return
	}

	deleteR, deleteErr :=
		mongoDb.
			DB(dbName).
			Table(tableName).
			AndAll(andQuery).
			OrAll(orQuery).
			Delete()

	var rawQuery any
	if deleteErr.Query != "" {
		rawQuery = json.RawMessage(deleteErr.Query)
	}
	if deleteR.Query != "" {
		rawQuery = json.RawMessage(deleteR.Query)
	}

	if deleteErr.Error != "" {
		c.JSON(deleteErr.Code, GenericErrorResponse{
			Code:     deleteErr.Code,
			Status:   deleteErr.Status,
			Error:    deleteErr.Error,
			Database: deleteErr.Database,
			Table:    deleteErr.Table,
			Query:    rawQuery,
		})
		return
	}

	c.JSON(deleteR.Code, MongoOperationsResultResponse{
		Code:      deleteR.Code,
		Status:    deleteR.Status,
		Database:  deleteR.Database,
		Table:     deleteR.Table,
		Operation: deleteR.Operation,
		Message:   deleteR.Message,
		Query:     rawQuery,
	})
}

// CustomQuery runs a raw MongoDB filter or aggregation pipeline.
func (h *Handler) CustomQuery(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	dbName := c.Param("db_name")
	tableName := c.Param("table_name")
	page := 1

	if c.Query("page") != "" {
		pageNumber, pageNumberErr := strconv.Atoi(c.Query("page"))
		if pageNumberErr != nil {
			log.Printf("Issue converting page number to int: %s", pageNumberErr.Error())
		} else {
			page = pageNumber
		}
	}

	perPage := 10

	if c.Query("per_page") != "" {
		perPageNumber, perPageNumberErr := strconv.Atoi(c.Query("per_page"))
		if perPageNumberErr != nil {
			log.Printf("Issue converting page number to int: %s", perPageNumberErr.Error())
		} else {
			perPage = perPageNumber
		}
	}

	asPipeline := false
	if c.Query("as_pipeline") != "" {
		asPipelineInput, asPipelineInputErr := strconv.ParseBool(c.Query("as_pipeline"))
		if asPipelineInputErr != nil {
			log.Printf("Issue converting as_pipeline to bool: %s", asPipelineInputErr.Error())
		}

		asPipeline = asPipelineInput
	}

	var customQuery string

	err := c.Request.ParseForm()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	customQuery = c.Request.Form.Get("payload")
	if customQuery == "" {
		c.JSON(http.StatusBadRequest, GenericErrorResponse{
			Code:     400,
			Status:   false,
			Error:    "Failed to provide data under the key 'payload'",
			Database: dbName,
			Table:    tableName,
		})
		return
	}

	customQueryResults, customQueryErr := mongoDb.
		DB(dbName).
		Table(tableName).
		Page(page).
		PerPage(perPage).
		ExecuteRaw(customQuery, asPipeline)

	if customQueryErr.Error != "" {
		c.JSON(customQueryErr.Code, GenericErrorResponse{
			Code:     customQueryErr.Code,
			Status:   customQueryErr.Status,
			Error:    customQueryErr.Error,
			Database: customQueryErr.Database,
			Table:    customQueryErr.Table,
			Query:    customQueryErr.Query,
		})
		return
	}

	c.JSON(customQueryResults.Code, SelectResultsResponse{
		Status:   customQueryResults.Status,
		Code:     customQueryResults.Code,
		Database: customQueryResults.Database,
		Table:    customQueryResults.Table,
		Count:    customQueryResults.Count,
		Pagination: SelectResultsPaginationResponse{
			TotalPages:  customQueryResults.Pagination.TotalPages,
			CurrentPage: customQueryResults.Pagination.CurrentPage,
			NextPage:    customQueryResults.Pagination.NextPage,
			PrevPage:    customQueryResults.Pagination.PrevPage,
			LastPage:    customQueryResults.Pagination.LastPage,
			PerPage:     customQueryResults.Pagination.PerPage,
		},
		Query:   customQueryResults.Query,
		Results: customQueryResults.Results,
	})
}

// Count counts documents, optionally filtered or grouped.
func (h *Handler) Count(c *gin.Context) {
	mongoDb := h.mongoDb.NewSession()
	dbName := c.Param("db_name")
	tableName := c.Param("table_name")
	var sort [][]any
	group := ""

	if c.Query("sort") != "" {
		sort = driver.ParseSort(c.Query("sort"))
	}

	if c.Query("group_by") != "" {
		group = c.Query("group_by")
	}

	andQuery, orQuery, ok := parseFilters(c)
	if !ok {
		return
	}

	results, resultsErr :=
		mongoDb.
			DB(dbName).
			Table(tableName).
			AndAll(andQuery).
			OrAll(orQuery).
			SortAll(sort).
			GroupAll(group).
			Count()

	var rawQuery any
	if resultsErr.Query != "" {
		rawQuery = json.RawMessage(resultsErr.Query)
	}
	if results.Query != "" {
		rawQuery = json.RawMessage(results.Query)
	}

	if resultsErr.Error != "" {
		c.JSON(resultsErr.Code, GenericErrorResponse{
			Code:     resultsErr.Code,
			Status:   resultsErr.Status,
			Error:    resultsErr.Error,
			Database: resultsErr.Database,
			Table:    resultsErr.Table,
			Query:    rawQuery,
		})
		return
	}

	c.JSON(results.Code, CountResultsResponse{
		Status:   results.Status,
		Code:     results.Code,
		Database: results.Database,
		Table:    results.Table,
		Count:    results.Count,
		Query:    rawQuery,
	})
}

// parseFilters reads query_and and query_or. When either cannot be understood
// it responds with a 400 and returns false: running the query without the
// broken condition would match more documents than the caller asked for.
func parseFilters(c *gin.Context) (andQuery [][]any, orQuery [][]any, ok bool) {
	reject := func(err error) ([][]any, [][]any, bool) {
		c.JSON(http.StatusBadRequest, GenericErrorResponse{
			Code:     http.StatusBadRequest,
			Status:   false,
			Error:    err.Error(),
			Database: c.Param("db_name"),
			Table:    c.Param("table_name"),
		})
		return nil, nil, false
	}

	// c.Query silently drops parameters that are not encoded correctly
	params, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		return reject(fmt.Errorf("invalid query string: %w", err))
	}
	for _, name := range []string{"query_and", "query_or"} {
		if len(params[name]) > 1 {
			return reject(fmt.Errorf("%s was given more than once; join conditions with |", name))
		}
	}

	autoConvert := true
	if raw := params.Get("auto_convert_inputs"); raw != "" {
		if autoConvert, err = strconv.ParseBool(raw); err != nil {
			return reject(fmt.Errorf("auto_convert_inputs must be true or false, got %q", raw))
		}
	}

	if andQuery, err = driver.ParseQuery(params.Get("query_and"), autoConvert); err != nil {
		return reject(fmt.Errorf("query_and: %w", err))
	}
	if orQuery, err = driver.ParseQuery(params.Get("query_or"), autoConvert); err != nil {
		return reject(fmt.Errorf("query_or: %w", err))
	}
	return andQuery, orQuery, true
}
