package driver

import (
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestQueryStringToFilter(t *testing.T) {
	const hex = "507f1f77bcf86cd799439011"
	const digits = "123456789012345678901234"
	oid, _ := primitive.ObjectIDFromHex(hex)
	digitsOid, _ := primitive.ObjectIDFromHex(digits)
	jan := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	feb := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		query    string
		field    string
		expected bson.M
	}{
		{"s,in,[a:b:3]", "s", bson.M{"$in": []any{"a", "b", 3}}},
		{"s,nin,[a:b]", "s", bson.M{"$nin": []any{"a", "b"}}},
		{"s,not_in,[a:b]", "s", bson.M{"$nin": []any{"a", "b"}}},
		{`s,in,["http://x":b]`, "s", bson.M{"$in": []any{"http://x", "b"}}},
		{"s,in,[O'Brien:b]", "s", bson.M{"$in": []any{"O'Brien", "b"}}},
		{"s,all,[a:b]", "s", bson.M{"$all": []any{"a", "b"}}},
		{"s,mod,[2:0]", "s", bson.M{"$mod": []any{int64(2), int64(0)}}},
		{"s,not_like,x", "s", bson.M{"$not": bson.M{"$regex": "x", "$options": "i"}}},
		{"s,not_regex,x", "s", bson.M{"$not": bson.M{"$regex": "x", "$options": "i"}}},
		{"s,like,123", "s", bson.M{"$regex": "123", "$options": "i"}},
		{"s,type,null", "s", bson.M{"$type": "null"}},
		{"s,size,3", "s", bson.M{"$size": int64(3)}},
		{"s,exists,false", "s", bson.M{"$exists": false}},
		{"s,=,Doe, John", "s", bson.M{"$eq": "Doe, John"}},
		{"s,between,[2026-01-01T00:00:00Z:2026-02-01T00:00:00Z]", "s", bson.M{"$gte": jan, "$lte": feb}},
		{"ref,=,ObjectId(" + hex + ")", "ref", bson.M{"$eq": oid}},
		{"_id,=," + hex, "_id", bson.M{"$eq": oid}},
		{"_id,=," + digits, "_id", bson.M{"$eq": digitsOid}},
		{"_id,in,[" + hex + ":custom]", "_id", bson.M{"$in": []any{oid, "custom"}}},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			parsed, err := ParseQuery(tt.query, true)
			if err != nil {
				t.Fatal(err)
			}
			mh := (&MongoDBHandler{}).NewSession().AndAll(parsed)
			if mh.filterErr != nil {
				t.Fatal(mh.filterErr)
			}
			if !reflect.DeepEqual(mh.query[tt.field], tt.expected) {
				t.Errorf("expected %#v, got %#v", tt.expected, mh.query[tt.field])
			}
		})
	}

	// "$exists" would treat the string "false" as true
	parsed, err := ParseQuery("s,exists,false", false)
	if err != nil || parsed[0][2] != false {
		t.Errorf("exists must be a boolean without auto-conversion, got %v, %v", parsed, err)
	}
}

func TestParseQueryRejects(t *testing.T) {
	for _, query := range []string{
		"s,mod,[2]", "s,mod,[0:1]", "s,mod,[a:b]", "s,size,x", "s,exists,maybe",
		"s,between,5", "s,between,[1:2:3]", "s,in,[]", "s,in,[a::b]", `s,in,["a:b]`,
	} {
		if parsed, err := ParseQuery(query, true); err == nil {
			t.Errorf("%s: expected an error, got %v", query, parsed)
		}
	}
}

func TestInvalidConditionBlocksEveryOperation(t *testing.T) {
	operations := map[string]func(*MongoDBHandler) MongoError{
		"find":   func(mh *MongoDBHandler) MongoError { _, err := mh.Find(); return err },
		"count":  func(mh *MongoDBHandler) MongoError { _, err := mh.Count(); return err },
		"update": func(mh *MongoDBHandler) MongoError { _, err := mh.Update(map[string]any{"x": 1}); return err },
		"delete": func(mh *MongoDBHandler) MongoError { _, err := mh.Delete(); return err },
	}
	for name, run := range operations {
		mh := (&MongoDBHandler{}).NewSession().Where("a", "=", 1).Where("b", "bogus", 2)
		if err := run(mh); err.Code != 400 {
			t.Errorf("%s: expected code 400, got %+v", name, err)
		}
	}
}

func TestSessionsAreIndependent(t *testing.T) {
	base := &MongoDBHandler{dbName: "default"}
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			name := fmt.Sprint("db", i)
			mh := base.NewSession().DB(name).Where("n", "=", i).SortBy(name, "asc")
			if mh.dbName != name || !reflect.DeepEqual(mh.query, map[string]any{"n": bson.M{"$eq": i}}) || len(mh.sort) != 1 {
				t.Errorf("session %d has foreign state: %s %v %v", i, mh.dbName, mh.query, mh.sort)
			}
		}()
	}
	wg.Wait()
	if base.dbName != "default" || base.query != nil || base.sort != nil {
		t.Errorf("sessions modified the parent handler")
	}
}
