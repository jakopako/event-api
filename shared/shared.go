package shared

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/jakopako/event-api/config"
	"github.com/jakopako/event-api/geo"
	"github.com/jakopako/event-api/models"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

const (
	EventCollectionName         = "events"
	NotificationCollectionName  = "notifications"
	ScraperStatusCollectionName = "status"
)

// RemoveDiacritics removes diacritical marks from a string
func RemoveDiacritics(s string) string {
	remover := runes.Remove(runes.Predicate(func(r rune) bool {
		return unicode.Is(unicode.Mn, r)
	}))
	t := transform.Chain(norm.NFD, remover, norm.NFC)
	result, _, _ := transform.String(t, s)
	return result
}

// NormalizeForSearch prepares a string for the normalized search fields. In
// addition to removing diacritics it folds the German sharp S so that
// "Großstadtgeflüster" and "Grossstadtgeflüster" normalize to the same text
// and can be found by the same search term.
func NormalizeForSearch(s string) string {
	return strings.NewReplacer("ß", "ss", "ẞ", "SS").Replace(RemoveDiacritics(s))
}

// sharpSInQuery matches any casing of "ss" in a normalized search term.
var sharpSInQuery = regexp.MustCompile(`(?i)ss`)

// normalizedSearchPattern returns a regular expression pattern for a
// normalized search term that matches both the "ss" and the "ß" spelling.
// Events indexed before sharp S folding still contain "ß" in their
// normalizedTitle, so both spellings have to be accepted.
func normalizedSearchPattern(normalized string) string {
	return sharpSInQuery.ReplaceAllString(regexp.QuoteMeta(normalized), `(?:ss|[ßẞ])`)
}

func FetchEvents(q models.Query) ([]models.Event, int64, int64, error) {
	if err := validateEventQuery(q); err != nil {
		return nil, 0, 0, err
	}

	eventCollection := config.MI.DB.Collection(EventCollectionName)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var events []models.Event
	filter := buildEventFilter(q, geo.AllMatchesCityCoordinates)
	findOptions := options.Find()
	findOptions.SetSort(bson.D{{Key: "date", Value: 1}})

	total, _ := eventCollection.CountDocuments(ctx, filter)

	findOptions.SetSkip((int64(q.Page) - 1) * q.Limit)
	findOptions.SetLimit(q.Limit)

	cursor, err := eventCollection.Find(ctx, filter, findOptions)
	if err != nil {
		return events, 0, 0, fmt.Errorf("events not found: %v", err)
	}
	defer cursor.Close(ctx)

	for cursor.Next(ctx) {
		var event models.Event
		cursor.Decode(&event)
		events = append(events, event)
	}

	last := int64(math.Ceil(float64(total) / float64(q.Limit)))
	if last < 1 && total > 0 {
		last = 1
	}
	return events, total, last, nil
}

func validateEventQuery(q models.Query) error {
	if q.Page < 1 {
		return errors.New("page parameter must be greater than 0")
	}
	if q.Limit < 1 {
		return errors.New("limit parameter must be greater than 0")
	}
	if q.Radius < 0 {
		return errors.New("radius parameter must be greater than or equal to 0")
	}
	return nil
}

func buildEventFilter(q models.Query, lookupCity func(string, string) ([]*models.MongoGeolocation, error)) bson.M {
	var filter primitive.M
	if q.StartDate != nil {
		if q.EndDate == nil {
			dateOperator := "$gte"
			if q.ExcludeStartDate {
				dateOperator = "$gt"
			}
			filter = bson.M{
				"$and": []bson.M{
					{
						"date": bson.M{
							dateOperator: q.StartDate,
						},
					},
				},
			}
		} else {
			filter = bson.M{
				"$and": []bson.M{
					{
						"date": bson.M{
							"$gte": q.StartDate,
						},
					},
					{
						"date": bson.M{
							"$lte": q.EndDate,
						},
					},
				},
			}
		}
	} else {
		filter = bson.M{
			"$and": []bson.M{},
		}
	}

	// Special handling for title to include normalized search
	if q.Title != "" {
		normalizedTitle := NormalizeForSearch(q.Title)
		filter["$and"] = append(filter["$and"].([]bson.M), bson.M{
			"$or": []bson.M{
				{
					"title": bson.M{
						"$regex": primitive.Regex{
							Pattern: regexp.QuoteMeta(q.Title),
							Options: "i",
						},
					},
				},
				{
					"normalizedTitle": bson.M{
						"$regex": primitive.Regex{
							Pattern: normalizedSearchPattern(normalizedTitle),
							Options: "i",
						},
					},
				},
			},
		})
	}

	for searchKey, searchValue := range map[string]string{"location": q.Location, "country": q.Country, "type": q.Type} {
		if searchValue != "" {
			filter["$and"] = append(filter["$and"].([]bson.M), bson.M{
				searchKey: bson.M{
					"$regex": primitive.Regex{
						Pattern: regexp.QuoteMeta(searchValue),
						Options: "i",
					},
				},
			})
		}
	}

	if len(q.Genres) > 0 {
		filter["$and"] = append(filter["$and"].([]bson.M), bson.M{
			"genres": bson.M{
				"$in": q.Genres,
			},
		})
	}

	if q.City != "" {
		cityFilter := bson.M{
			"$or": []bson.M{
				{
					"city": bson.M{
						"$regex": primitive.Regex{
							Pattern: q.City,
							Options: "i",
						},
					},
				},
			},
		}
		if q.Radius > 0 {
			// near in or not supported: https://jira.mongodb.org/browse/SERVER-13974
			if geolocs, err := lookupCity(q.City, q.Country); err == nil && len(geolocs) > 0 {
				earthRadiusKm := 6378.1
				radiusFilter := bson.D{
					{Key: "address.geolocation.coordinates", Value: bson.D{
						{Key: "$geoWithin", Value: bson.D{ // we need to use geoWithin for CountDocuments to properly work, see https://www.mongodb.com/docs/manual/reference/method/db.collection.countDocuments/#query-restrictions
							{Key: "$centerSphere", Value: bson.A{geolocs[0].Coordinates, float64(q.Radius) / earthRadiusKm}},
						}},
					}},
				}
				cityFilter["$or"] = append(cityFilter["$or"].([]bson.M), radiusFilter.Map())
			}
		}
		filter["$and"] = append(filter["$and"].([]bson.M), cityFilter)
	} else if q.Lat != nil && q.Lon != nil {
		earthRadiusKm := 6378.1
		if q.Radius > 0 {
			filter["$and"] = append(filter["$and"].([]bson.M), bson.M{
				"address.geolocation.coordinates": bson.M{
					"$geoWithin": bson.M{
						"$centerSphere": bson.A{bson.A{*q.Lon, *q.Lat}, float64(q.Radius) / earthRadiusKm},
					},
				},
			})
		} else {
			filter["$and"] = append(filter["$and"].([]bson.M), bson.M{
				"address.geolocation.coordinates": bson.A{*q.Lon, *q.Lat},
			})
		}
	}

	if conditions := filter["$and"].([]bson.M); len(conditions) == 0 {
		delete(filter, "$and")
	}

	return filter
}
