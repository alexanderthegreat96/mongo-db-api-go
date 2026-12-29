package driver

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alexanderthegreat96/go-ordered-map/omap"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func ToString(v any) string {
	return fmt.Sprint(v)
}

func foundInList(input string, list []string) bool {
	if len(list) > 0 {
		if slices.Contains(list, input) {
			return true
		}
	}
	return false
}

func convertStringToType(value string) any {
	val := strings.ToLower(strings.TrimSpace(value))

	if val == "null" {
		return nil
	}

	if val == "true" {
		return true
	}
	if val == "false" {
		return false
	}

	if int64Val, err := strconv.ParseInt(value, 10, 64); err == nil {
		if int64Val <= int64(^uint32(0)>>1) {
			return int(int64Val)
		}
		return int64Val
	}

	if floatVal, err := strconv.ParseFloat(value, 64); err == nil {
		return floatVal
	}

	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t
	}

	if ts, err := strconv.ParseInt(value, 10, 64); err == nil {
		if ts > 1e12 {
			return time.UnixMilli(ts)
		}
		return time.Unix(ts, 0)
	}

	if oid, err := primitive.ObjectIDFromHex(value); err == nil {
		return oid
	}

	var jsonResult any
	if err := json.Unmarshal([]byte(value), &jsonResult); err == nil {
		return jsonResult
	}

	return value
}

// will process the value
// applying auto-conversion
// if specifically stated or not
func processValue(raw string, autoConversion bool) any {
	raw = strings.TrimSpace(raw)

	useAutoConvert := autoConversion
	if strings.HasSuffix(raw, `/a`) {
		useAutoConvert = true
		raw = strings.TrimSpace(raw[:len(raw)-2])
	} else if strings.HasSuffix(raw, `/n`) {
		useAutoConvert = false
		raw = strings.TrimSpace(raw[:len(raw)-2])
	}

	if len(raw) >= 2 && ((raw[0] == '"' && raw[len(raw)-1] == '"') ||
		(raw[0] == '\'' && raw[len(raw)-1] == '\'')) {
		return raw[1 : len(raw)-1]
	}

	if useAutoConvert {
		return convertStringToType(raw)
	}
	return raw

}

// queryOperators maps every operator accepted in a query string to the
// name MapOperators knows it by.
var queryOperators = map[string]string{
	"=": "=", "!=": "!=", "<>": "<>", "<": "<", "<=": "<=", ">": ">", ">=": ">=",
	"like": "like", "_like_": "like", "ilike": "ilike", "_i_like_": "ilike", "not_like": "not_like",
	"&": "&", "^": "^", "<<": "<<", ">>": ">>",
	"rlike": "rlike", "regexp": "regexp", "not_regexp": "not_regexp",
	"regex": "regex", "not_regex": "not_regex",
	"in": "in", "nin": "nin", "not_in": "nin", "all": "all", "between": "between",
	"exists": "exists", "type": "type", "mod": "mod", "size": "size",
	"where": "where", "text": "text", "slice": "slice", "elemmatch": "elemmatch",
	"geowithin": "geowithin", "geointersects": "geointersects",
	"near": "near", "nearsphere": "nearsphere", "geometry": "geometry", "maxdistance": "maxdistance",
	"center": "center", "centersphere": "centersphere", "box": "box", "polygon": "polygon",
	"uniquedocs": "uniquedocs",
}

// ParseQuery parses "field,operator,value|field,operator,value".
//
// Any clause that cannot be understood is an error. Clauses must never be
// skipped: a missing condition widens the filter, and for deletes and updates
// that means touching documents the caller did not ask for.
func ParseQuery(queryString string, autoConvertTypes bool) ([][]any, error) {
	if strings.HasPrefix(queryString, "[") && strings.HasSuffix(queryString, "]") {
		queryString = queryString[1 : len(queryString)-1]
	}

	var parsed [][]any
	for _, clause := range strings.Split(queryString, "|") {
		if strings.TrimSpace(clause) == "" {
			continue
		}

		// the value is everything after the second comma, so it may contain commas
		parts := strings.SplitN(clause, ",", 3)
		if len(parts) != 3 {
			return nil, fmt.Errorf("invalid condition %q: expected field,operator,value", clause)
		}

		key := strings.TrimSpace(parts[0])
		op, known := queryOperators[strings.TrimSpace(parts[1])]
		if !known {
			return nil, fmt.Errorf("invalid condition %q: unknown operator %q", clause, strings.TrimSpace(parts[1]))
		}

		value, err := parseOperand(key, op, strings.TrimSpace(parts[2]), autoConvertTypes)
		if err != nil {
			return nil, fmt.Errorf("invalid condition %q: %w", clause, err)
		}
		parsed = append(parsed, []any{key, op, value})
	}

	return parsed, nil
}

// parseOperand converts the raw value into the shape the operator requires.
func parseOperand(key, op, raw string, autoConvertTypes bool) (any, error) {
	switch op {
	case "between":
		items, err := splitList(raw)
		if err != nil {
			return nil, err
		}
		// RFC3339 dates contain the separator themselves: rejoin both halves
		if half := len(items) / 2; len(items) > 2 && len(items)%2 == 0 {
			low, high := strings.Join(items[:half], ":"), strings.Join(items[half:], ":")
			_, lowErr := time.Parse(time.RFC3339, low)
			_, highErr := time.Parse(time.RFC3339, high)
			if lowErr == nil && highErr == nil {
				items = []string{low, high}
			}
		}
		if len(items) != 2 {
			return nil, errors.New("between expects [min:max]")
		}
		return parseValues(key, items, autoConvertTypes)

	case "in", "nin", "all":
		items, err := splitList(raw)
		if err != nil {
			return nil, err
		}
		return parseValues(key, items, autoConvertTypes)

	case "mod":
		items, err := splitList(raw)
		if err != nil {
			return nil, err
		}
		if len(items) != 2 {
			return nil, errors.New("mod expects [divisor:remainder]")
		}
		divisor, divisorErr := strconv.ParseInt(items[0], 10, 64)
		remainder, remainderErr := strconv.ParseInt(items[1], 10, 64)
		if divisorErr != nil || remainderErr != nil || divisor == 0 {
			return nil, errors.New("mod expects two integers and a non-zero divisor")
		}
		return []any{divisor, remainder}, nil

	case "exists":
		// "$exists" treats any non-empty string as true, even "false"
		exists, err := strconv.ParseBool(ToString(processValue(raw, false)))
		if err != nil {
			return nil, errors.New("exists expects true or false")
		}
		return exists, nil

	case "size":
		size, err := strconv.ParseInt(ToString(processValue(raw, false)), 10, 64)
		if err != nil || size < 0 {
			return nil, errors.New("size expects a non-negative integer")
		}
		return size, nil

	case "type":
		// a BSON type alias ("null", "int") or its number
		name := ToString(processValue(raw, false))
		if number, err := strconv.Atoi(name); err == nil {
			return number, nil
		}
		return name, nil

	case "like", "ilike", "not_like", "rlike", "regex", "regexp", "not_regex", "not_regexp":
		// patterns are always strings, even when they look like numbers
		return ToString(processValue(raw, false)), nil
	}

	return parseValue(key, raw, autoConvertTypes)
}

func parseValues(key string, items []string, autoConvertTypes bool) ([]any, error) {
	values := make([]any, 0, len(items))
	for _, item := range items {
		value, err := parseValue(key, item, autoConvertTypes)
		if err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, nil
}

func parseValue(key, raw string, autoConvertTypes bool) (any, error) {
	if strings.HasPrefix(raw, "ObjectId(") && strings.HasSuffix(raw, ")") {
		hex := strings.Trim(raw[len("ObjectId("):len(raw)-1], `"' `)
		oid, err := primitive.ObjectIDFromHex(hex)
		if err != nil {
			return nil, fmt.Errorf("%q is not a valid ObjectId", hex)
		}
		return oid, nil
	}
	// checked before auto-conversion, which reads an all-digit id as a float
	if key == "_id" {
		if oid, err := primitive.ObjectIDFromHex(raw); err == nil {
			return oid, nil
		}
	}
	return processValue(raw, autoConvertTypes), nil
}

// splitList splits "[a:b:c]". Quote an item to keep a ":" inside it.
func splitList(raw string) ([]string, error) {
	raw = strings.TrimSuffix(strings.TrimPrefix(raw, "["), "]")

	var items []string
	var quote rune
	start, atItemStart := 0, true
	for i, char := range raw {
		switch {
		case quote != 0:
			if char == quote {
				quote = 0
			}
		case atItemStart && (char == '"' || char == '\''):
			quote = char
			atItemStart = false
		case char == ':':
			items = append(items, strings.TrimSpace(raw[start:i]))
			start, atItemStart = i+1, true
		case char != ' ':
			atItemStart = false
		}
	}
	if quote != 0 {
		return nil, errors.New("unterminated quote in list")
	}
	items = append(items, strings.TrimSpace(raw[start:]))

	if slices.Contains(items, "") {
		return nil, errors.New("list is empty or has an empty item")
	}
	return items, nil
}

func ParseSort(queryString string) [][]any {
	var parsed [][]any
	if strings.HasPrefix(queryString, "[") && strings.HasSuffix(queryString, "]") {
		queryString = strings.ReplaceAll(queryString, "[", "")
		queryString = strings.ReplaceAll(queryString, "]", "")

		if strings.Contains(queryString, "|") {
			items := strings.Split(queryString, "|")
			if len(items) > 0 {
				for _, item := range items {
					if strings.Contains(item, ":") {
						parts := strings.Split(item, ":")
						if len(parts) == 2 {
							parsed = append(parsed, []any{parts[0], parts[1]})
						}
					}
					if strings.Contains(item, ",") {
						parts := strings.Split(item, ",")
						if len(parts) == 2 {
							parsed = append(parsed, []any{parts[0], parts[1]})
						}
					}
				}
			}
		} else {
			if strings.Contains(queryString, ":") {
				parts := strings.Split(queryString, ":")
				if len(parts) == 2 {
					parsed = append(parsed, []any{parts[0], parts[1]})
				}
			}

			if strings.Contains(queryString, ",") {
				parts := strings.Split(queryString, ",")
				if len(parts) == 2 {
					parsed = append(parsed, []any{parts[0], parts[1]})
				}
			}
		}
		return parsed
	}

	return nil
}

func ConvertJsonToData(jsonInput string) (any, error) {
	var result any
	err := json.Unmarshal([]byte(jsonInput), &result)
	if err != nil {
		return nil, errors.New("the input string is not a valid JSON")
	}
	return result, nil
}

func ConvertJsonToMap(jsonInput string) (map[string]any, error) {
	var result map[string]any
	err := json.Unmarshal([]byte(jsonInput), &result)
	if err != nil {
		return nil, errors.New("the input string is not a valid JSON")
	}
	return result, nil
}

func ConvertMapToJsonOrdered(m map[string]any) (string, error) {

	om := omap.NewOrderedMap()
	for key, value := range m {
		om.AddPair(key, value)
	}

	jsonBytes, err := om.Map.MarshalJSON()
	if err != nil {
		return "", fmt.Errorf("error converting ordered map to JSON: %v", err)
	}

	return string(jsonBytes), nil
}

func AppendCreatedAtToJson(jsonStr string) bson.D {
	om := omap.NewOrderedMap().FromJSON(jsonStr)

	now := time.Now()
	om.AddPair("created_at", now)
	om.AddPair("updated_at", now)

	var result bson.D
	om.ForEach(func(key string, value any) {
		result = append(result, bson.E{Key: key, Value: value})
	})
	return result
}

func AppendUpdatedAtToJson(jsonStr string) bson.D {
	om := omap.NewOrderedMap().FromJSON(jsonStr)

	now := time.Now()
	om.AddPair("updated_at", now)

	var result bson.D
	om.ForEach(func(key string, value any) {
		result = append(result, bson.E{Key: key, Value: value})
	})
	return result
}

func MapOperators(operator string, value any) (any, error) {
	operatorMap := map[string]any{
		"=":             bson.M{"$eq": value},
		"!=":            bson.M{"$ne": value},
		"<>":            bson.M{"$ne": value},
		"<":             bson.M{"$lt": value},
		"<=":            bson.M{"$lte": value},
		">":             bson.M{"$gt": value},
		">=":            bson.M{"$gte": value},
		"like":          bson.M{"$regex": value, "$options": "i"},
		"not_like":      bson.M{"$not": bson.M{"$regex": value, "$options": "i"}},
		"ilike":         bson.M{"$regex": value, "$options": "i"},
		"&":             bson.M{"$bitsAllSet": value},
		"|":             bson.M{"$bitsAnySet": value},
		"^":             bson.M{"$bitsAllClear": value},
		"<<":            bson.M{"$bitsAllClear": value},
		">>":            bson.M{"$bitsAnyClear": value},
		"rlike":         bson.M{"$regex": value},
		"regexp":        bson.M{"$regex": value},
		"not_regexp":    bson.M{"$not": bson.M{"$regex": value, "$options": "i"}},
		"exists":        bson.M{"$exists": value},
		"type":          bson.M{"$type": value},
		"mod":           bson.M{"$mod": value},
		"where":         bson.M{"$where": value},
		"in":            bson.M{"$in": value},
		"nin":           bson.M{"$nin": value},
		"not_in":        bson.M{"$nin": value},
		"all":           bson.M{"$all": value},
		"size":          bson.M{"$size": value},
		"regex":         bson.M{"$regex": value},
		"not_regex":     bson.M{"$not": bson.M{"$regex": value, "$options": "i"}},
		"text":          bson.M{"$text": value},
		"slice":         bson.M{"$slice": value},
		"elemmatch":     bson.M{"$elemMatch": value},
		"geowithin":     bson.M{"$geoWithin": value},
		"geointersects": bson.M{"$geoIntersects": value},
		"near":          bson.M{"$near": value},
		"nearsphere":    bson.M{"$nearSphere": value},
		"geometry":      bson.M{"$geometry": value},
		"maxdistance":   bson.M{"$maxDistance": value},
		"center":        bson.M{"$center": value},
		"centersphere":  bson.M{"$centerSphere": value},
		"box":           bson.M{"$box": value},
		"polygon":       bson.M{"$polygon": value},
		"uniquedocs":    bson.M{"$uniqueDocs": value},
	}
	if operator == "between" {
		v, ok := value.([]any)
		if !ok || len(v) != 2 {
			return nil, errors.New("value must be a slice with exactly two elements for 'between'")
		}
		return bson.M{"$gte": v[0], "$lte": v[1]}, nil
	}
	mappedValue, exists := operatorMap[operator]
	if !exists {
		return nil, fmt.Errorf("unknown operator: %s", operator)
	}
	return mappedValue, nil
}

// older implementation
// i left it here in case I need to
// go back to it, although, probably not
//func ParseQuery(queryString string, autoConvertTypes bool) [][]any {
//	operators := []string{
//		"=",
//		"!=",
//		"<>",
//		"<",
//		"<=",
//		">",
//		">=",
//		"like",
//		"_like_",
//		"_i_like_",
//		"not_like",
//		"ilike",
//		"&",
//		"|",
//		"^",
//		"<<",
//		">>",
//		"rlike",
//		"regexp",
//		"not_regexp",
//		"exists",
//		"type",
//		"mod",
//		"where",
//		"all",
//		"size",
//		"regex",
//		"not_regex",
//		"text",
//		"slice",
//		"elemmatch",
//		"geowithin",
//		"geointersects",
//		"near",
//		"nearsphere",
//		"geometry",
//		"maxdistance",
//		"center",
//		"centersphere",
//		"box",
//		"polygon",
//		"uniquedocs",
//		"between",
//	}
//
//	var parsed [][]any
//
//	// only removing the outer brackets
//	if strings.HasPrefix(queryString, "[") && strings.HasSuffix(queryString, "]") {
//		queryString = queryString[1 : len(queryString)-1]
//	}
//
//	if strings.Contains(queryString, "|") {
//		items := strings.Split(queryString, "|")
//		if len(items) > 0 {
//			for _, item := range items {
//				parts := strings.Split(item, ",")
//				if len(parts) == 3 {
//					key := strings.TrimSpace(ToString(parts[0]))
//					operator := strings.TrimSpace(ToString(parts[1]))
//					value := strings.TrimSpace(ToString(parts[2]))
//
//					if foundInList(operator, operators) {
//						if operator == "between" {
//							value = strings.ReplaceAll(value, "[", "")
//							value = strings.ReplaceAll(value, "]", "")
//							betweenParts := strings.Split(value, ":")
//							if len(betweenParts) == 2 {
//								low := convertStringToType(strings.TrimSpace(betweenParts[0]))
//								high := convertStringToType(strings.TrimSpace(betweenParts[1]))
//								parsed = append(parsed, []any{key, operator, []any{low, high}})
//							}
//						} else {
//							operator = strings.ReplaceAll(operator, "_", "")
//							parsed = append(parsed, []any{key, operator, convertStringToType(value)})
//						}
//					}
//				}
//			}
//		}
//	} else {
//		parts := strings.Split(queryString, ",")
//		if len(parts) == 3 {
//			key := strings.TrimSpace(ToString(parts[0]))
//			operator := strings.TrimSpace(ToString(parts[1]))
//			value := strings.TrimSpace(ToString(parts[2]))
//
//			if foundInList(operator, operators) {
//				if operator == "between" {
//					value = strings.ReplaceAll(value, "[", "")
//					value = strings.ReplaceAll(value, "]", "")
//					betweenParts := strings.Split(value, ":")
//					if len(betweenParts) == 2 {
//						low := convertStringToType(strings.TrimSpace(betweenParts[0]))
//						high := convertStringToType(strings.TrimSpace(betweenParts[1]))
//						parsed = append(parsed, []any{key, operator, []any{low, high}})
//					}
//				} else {
//					operator = strings.ReplaceAll(operator, "_", "")
//					parsed = append(parsed, []any{key, operator, convertStringToType(value)})
//				}
//			}
//		}
//	}
//
//	return parsed
//}
