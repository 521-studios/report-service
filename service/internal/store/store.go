// Package store keeps reports in one DynamoDB table, keyed by pk:
//
//	REPORT#<id>        a report. Indexes by_status and by_sub list them, newest first.
//	LIMIT#<day>        how many reports everyone sent that UTC day (ttl)
//	LIMIT#<day>#<sub>  how many one person sent (ttl)
//	BLOCK#<sub>        a person who may not send reports
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// Limits per UTC day (report-a-problem.md §4).
const (
	PerPerson = 10
	PerDay    = 200
)

type Status string

const (
	New      Status = "new"
	Accepted Status = "accepted"
	Fixed    Status = "fixed"
	Declined Status = "declined"
)

func (s Status) Valid() bool  { return s == New || s == Accepted || s.Closed() }
func (s Status) Closed() bool { return s == Fixed || s == Declined }

// Mark is one shape drawn over the image, in image pixels. Only the fields of
// its type are set.
type Mark struct {
	Type string   `json:"type" dynamodbav:"type"`
	X    *float64 `json:"x,omitempty" dynamodbav:"x,omitempty"`
	Y    *float64 `json:"y,omitempty" dynamodbav:"y,omitempty"`
	W    *float64 `json:"w,omitempty" dynamodbav:"w,omitempty"`
	H    *float64 `json:"h,omitempty" dynamodbav:"h,omitempty"`
	X1   *float64 `json:"x1,omitempty" dynamodbav:"x1,omitempty"`
	Y1   *float64 `json:"y1,omitempty" dynamodbav:"y1,omitempty"`
	X2   *float64 `json:"x2,omitempty" dynamodbav:"x2,omitempty"`
	Y2   *float64 `json:"y2,omitempty" dynamodbav:"y2,omitempty"`
	Text *string  `json:"text,omitempty" dynamodbav:"text,omitempty"`
}

// Summary is what the lists carry (and what the indexes project).
type Summary struct {
	ID        string    `json:"id" dynamodbav:"id"`
	Sub       string    `json:"sub" dynamodbav:"sub"`
	App       string    `json:"app" dynamodbav:"app"`
	Kind      string    `json:"kind" dynamodbav:"kind"`
	Title     string    `json:"title" dynamodbav:"title"` // the note's first line
	Status    Status    `json:"status" dynamodbav:"status"`
	Reply     string    `json:"reply,omitempty" dynamodbav:"reply,omitempty"`
	Unread    bool      `json:"unread" dynamodbav:"unread"` // answered, and the reporter hasn't looked
	CreatedAt time.Time `json:"created_at" dynamodbav:"created_at"`
}

type Report struct {
	Summary
	Note        string `json:"note" dynamodbav:"note"`
	Marks       []Mark `json:"marks" dynamodbav:"marks"`
	Version     string `json:"version,omitempty" dynamodbav:"version,omitempty"`
	Page        string `json:"page,omitempty" dynamodbav:"page,omitempty"`
	Screen      string `json:"screen,omitempty" dynamodbav:"screen,omitempty"`
	Browser     string `json:"browser,omitempty" dynamodbav:"browser,omitempty"`
	GameID      string `json:"game_id,omitempty" dynamodbav:"game_id,omitempty"`
	EncounterID string `json:"encounter_id,omitempty" dynamodbav:"encounter_id,omitempty"`
	// Image is the folder holding the image, or "" if none was offered.
	Image string `json:"-" dynamodbav:"image,omitempty"`
	// Picture is the image's SHA-256 when an admin first opened the report,
	// NoPicture if none had come by then, or "" before that.
	Picture string `json:"-" dynamodbav:"picture,omitempty"`
}

// NoPicture is a Report's Picture when its image never came.
const NoPicture = "none"

var (
	ErrNotFound     = errors.New("store: no such report")
	ErrMoved        = errors.New("store: the report's image is in another folder now")
	ErrBlocked      = errors.New("store: this person may not send reports")
	ErrPersonLimit  = errors.New("store: this person's reports for today are used up")
	ErrDayLimit     = errors.New("store: everyone's reports for today are used up")
	errTransactBusy = errors.New("store: too many reports at once")
)

// ConflictError means the report wasn't in the status the caller expected.
type ConflictError struct{ Status Status }

func (e *ConflictError) Error() string { return "store: report is " + string(e.Status) }

type Store struct {
	DB    *dynamodb.Client
	Table string
}

// NewID is 32 hex digits that sort by time: 12 of milliseconds, 20 random.
func NewID(now time.Time) string {
	b := make([]byte, 10)
	rand.Read(b) // never fails (crypto/rand)
	return fmt.Sprintf("%012x", now.UnixMilli()) + hex.EncodeToString(b)
}

func key(pk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": str(pk)}
}

func str(s string) types.AttributeValue { return &types.AttributeValueMemberS{Value: s} }
func num(n int64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatInt(n, 10)}
}

// Create stores r and counts it against both daily limits, in one
// transaction, so parallel sends can't pass a limit.
func (s *Store) Create(ctx context.Context, r Report) error {
	item, err := attributevalue.MarshalMap(r)
	if err != nil {
		return fmt.Errorf("store: marshal: %w", err)
	}
	item["pk"] = str("REPORT#" + r.ID)
	at := r.CreatedAt.UTC()
	day := "LIMIT#" + at.Format(time.DateOnly)
	count := func(pk string, limit int64) types.TransactWriteItem {
		return types.TransactWriteItem{Update: &types.Update{
			TableName:                &s.Table,
			Key:                      key(pk),
			UpdateExpression:         aws.String("SET #ttl = :ttl ADD n :one"),
			ConditionExpression:      aws.String("attribute_not_exists(n) OR n < :limit"),
			ExpressionAttributeNames: map[string]string{"#ttl": "ttl"},
			ExpressionAttributeValues: map[string]types.AttributeValue{
				":one": num(1), ":limit": num(limit), ":ttl": num(at.Add(72 * time.Hour).Unix()),
			},
		}}
	}
	in := &dynamodb.TransactWriteItemsInput{TransactItems: []types.TransactWriteItem{
		{ConditionCheck: &types.ConditionCheck{TableName: &s.Table, Key: key("BLOCK#" + r.Sub), ConditionExpression: aws.String("attribute_not_exists(pk)")}},
		count(day+"#"+r.Sub, PerPerson),
		count(day, PerDay),
		{Put: &types.Put{TableName: &s.Table, Item: item, ConditionExpression: aws.String("attribute_not_exists(pk)")}},
	}}
	// Everyone's reports touch the day's counter, so two at once can conflict.
	for try := 1; ; try++ {
		_, err := s.DB.TransactWriteItems(ctx, in)
		if err = createError(err); !errors.Is(err, errTransactBusy) || try == 5 {
			return err
		}
		select {
		case <-time.After(time.Duration(try) * 50 * time.Millisecond):
		case <-ctx.Done():
			return fmt.Errorf("%w: %w", err, ctx.Err())
		}
	}
}

// createError turns a cancelled transaction into the reason, by position.
func createError(err error) error {
	var cancelled *types.TransactionCanceledException
	if err == nil {
		return nil
	}
	if !errors.As(err, &cancelled) {
		return fmt.Errorf("store: create: %w", err)
	}
	for i, why := range []error{ErrBlocked, ErrPersonLimit, ErrDayLimit} {
		if i < len(cancelled.CancellationReasons) && aws.ToString(cancelled.CancellationReasons[i].Code) == "ConditionalCheckFailed" {
			return why
		}
	}
	for _, r := range cancelled.CancellationReasons {
		if aws.ToString(r.Code) == "TransactionConflict" {
			return errTransactBusy
		}
	}
	return fmt.Errorf("store: create: %w", err)
}

func (s *Store) Get(ctx context.Context, id string) (Report, error) {
	out, err := s.DB.GetItem(ctx, &dynamodb.GetItemInput{TableName: &s.Table, Key: key("REPORT#" + id), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return Report{}, fmt.Errorf("store: get: %w", err)
	}
	if out.Item == nil {
		return Report{}, ErrNotFound
	}
	return decode[Report](out.Item)
}

// List returns reports in one status, newest first, older than before if set.
func (s *Store) List(ctx context.Context, status Status, before string, limit int32) ([]Summary, error) {
	in := s.byStatus(status)
	if before != "" {
		in.KeyConditionExpression = aws.String("#status = :status AND id < :before")
		in.ExpressionAttributeValues[":before"] = str(before)
	}
	in.Limit = &limit
	return s.page(ctx, in)
}

// Mine returns a person's newest reports.
func (s *Store) Mine(ctx context.Context, sub string, limit int32) ([]Summary, error) {
	in := s.bySub(sub)
	in.Limit = &limit
	return s.page(ctx, in)
}

func (s *Store) page(ctx context.Context, in *dynamodb.QueryInput) ([]Summary, error) {
	out, err := s.DB.Query(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("store: query: %w", err)
	}
	list := make([]Summary, 0, len(out.Items))
	for _, item := range out.Items {
		r, err := decode[Summary](item)
		if err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, nil
}

// CountNew is how many reports nobody has read yet.
func (s *Store) CountNew(ctx context.Context) (int, error) {
	return s.count(ctx, s.byStatus(New))
}

// HasUnread says whether a person has an answer they haven't looked at.
func (s *Store) HasUnread(ctx context.Context, sub string) (bool, error) {
	in := s.bySub(sub)
	in.FilterExpression = aws.String("unread = :true")
	in.ExpressionAttributeValues[":true"] = &types.AttributeValueMemberBOOL{Value: true}
	n, err := s.count(ctx, in)
	return n > 0, err
}

func (s *Store) count(ctx context.Context, in *dynamodb.QueryInput) (int, error) {
	in.Select = types.SelectCount
	n := 0
	for p := dynamodb.NewQueryPaginator(s.DB, in); p.HasMorePages(); {
		out, err := p.NextPage(ctx)
		if err != nil {
			return 0, fmt.Errorf("store: count: %w", err)
		}
		n += int(out.Count)
	}
	return n, nil
}

func (s *Store) byStatus(status Status) *dynamodb.QueryInput {
	return &dynamodb.QueryInput{
		TableName: &s.Table, IndexName: aws.String("by_status"),
		KeyConditionExpression:    aws.String("#status = :status"),
		ExpressionAttributeNames:  map[string]string{"#status": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":status": str(string(status))},
		ScanIndexForward:          aws.Bool(false),
	}
}

func (s *Store) bySub(sub string) *dynamodb.QueryInput {
	return &dynamodb.QueryInput{
		TableName: &s.Table, IndexName: aws.String("by_sub"),
		KeyConditionExpression:    aws.String("#sub = :sub"),
		ExpressionAttributeNames:  map[string]string{"#sub": "sub"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":sub": str(sub)},
		ScanIndexForward:          aws.Bool(false),
	}
}

// Move changes a report's status, only if it is still in from. Fixed and
// declined carry the answer, which shows the reporter a dot. image is the
// folder the image is in afterwards.
func (s *Store) Move(ctx context.Context, id string, from, to Status, reply, image string) error {
	update := "SET #status = :to, unread = :unread, image = :image"
	values := map[string]types.AttributeValue{
		":from": str(string(from)), ":to": str(string(to)), ":image": str(image),
		":unread": &types.AttributeValueMemberBOOL{Value: to.Closed()},
	}
	if reply == "" {
		update += " REMOVE reply"
	} else {
		update += ", reply = :reply"
		values[":reply"] = str(reply)
	}
	_, err := s.DB.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: &s.Table, Key: key("REPORT#" + id),
		UpdateExpression:                    &update,
		ConditionExpression:                 aws.String("#status = :from"),
		ExpressionAttributeNames:            map[string]string{"#status": "status"},
		ExpressionAttributeValues:           values,
		ReturnValuesOnConditionCheckFailure: types.ReturnValuesOnConditionCheckFailureAllOld,
	})
	var failed *types.ConditionalCheckFailedException
	switch {
	case errors.As(err, &failed) && failed.Item == nil:
		return ErrNotFound
	case errors.As(err, &failed):
		now, err := decode[Summary](failed.Item)
		if err != nil {
			return err
		}
		return &ConflictError{Status: now.Status}
	case err != nil:
		return fmt.Errorf("store: move: %w", err)
	}
	return nil
}

// Pin records which picture a report has, once: it returns the one recorded
// first, whoever asks later. It is ErrMoved if the image has left folder, where
// the caller looked for it.
func (s *Store) Pin(ctx context.Context, id, folder, picture string) (string, error) {
	out, err := s.DB.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: &s.Table, Key: key("REPORT#" + id),
		UpdateExpression:                    aws.String("SET picture = if_not_exists(picture, :picture)"),
		ConditionExpression:                 aws.String("image = :folder"),
		ExpressionAttributeValues:           map[string]types.AttributeValue{":picture": str(picture), ":folder": str(folder)},
		ReturnValues:                        types.ReturnValueUpdatedNew,
		ReturnValuesOnConditionCheckFailure: types.ReturnValuesOnConditionCheckFailureAllOld,
	})
	var failed *types.ConditionalCheckFailedException
	switch {
	case errors.As(err, &failed) && failed.Item == nil:
		return "", ErrNotFound
	case errors.As(err, &failed):
		return "", ErrMoved
	case err != nil:
		return "", fmt.Errorf("store: pin: %w", err)
	}
	rep, err := decode[Report](out.Attributes)
	return rep.Picture, err
}

// Unpin gives a report no picture, for good, once the one it had is gone or
// replaced. It is ErrMoved if the report no longer has that one, in folder.
func (s *Store) Unpin(ctx context.Context, id, folder, picture string) error {
	_, err := s.DB.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: &s.Table, Key: key("REPORT#" + id),
		UpdateExpression:    aws.String("SET picture = :none"),
		ConditionExpression: aws.String("image = :folder AND picture = :picture"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":none": str(NoPicture), ":folder": str(folder), ":picture": str(picture),
		},
	})
	var failed *types.ConditionalCheckFailedException
	switch {
	case errors.As(err, &failed):
		return ErrMoved
	case err != nil:
		return fmt.Errorf("store: unpin: %w", err)
	}
	return nil
}

// Seen clears the dot on a person's own report. Someone else's, or one that
// is gone, is ignored.
func (s *Store) Seen(ctx context.Context, sub, id string) error {
	_, err := s.DB.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: &s.Table, Key: key("REPORT#" + id),
		UpdateExpression:         aws.String("SET unread = :false"),
		ConditionExpression:      aws.String("#sub = :sub"),
		ExpressionAttributeNames: map[string]string{"#sub": "sub"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":sub": str(sub), ":false": &types.AttributeValueMemberBOOL{Value: false},
		},
	})
	var failed *types.ConditionalCheckFailedException
	if err != nil && !errors.As(err, &failed) {
		return fmt.Errorf("store: seen: %w", err)
	}
	return nil
}

// Person returns every report a person sent, newest first, and whether they
// are blocked.
func (s *Store) Person(ctx context.Context, sub string) (reports []Report, blocked bool, err error) {
	for p := dynamodb.NewQueryPaginator(s.DB, s.bySub(sub)); p.HasMorePages(); {
		out, err := p.NextPage(ctx)
		if err != nil {
			return nil, false, fmt.Errorf("store: query: %w", err)
		}
		for _, item := range out.Items {
			sum, err := decode[Summary](item)
			if err != nil {
				return nil, false, err
			}
			r, err := s.Get(ctx, sum.ID)
			if errors.Is(err, ErrNotFound) { // deleted since; the index lags
				continue
			}
			if err != nil {
				return nil, false, err
			}
			reports = append(reports, r)
		}
	}
	out, err := s.DB.GetItem(ctx, &dynamodb.GetItemInput{TableName: &s.Table, Key: key("BLOCK#" + sub), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return nil, false, fmt.Errorf("store: get block: %w", err)
	}
	return reports, out.Item != nil, nil
}

// DeletePerson deletes every report a person sent and returns how many.
// before runs for each one first, newest first (it deletes the image), so a
// failure leaves the record, and running it again finishes the job.
func (s *Store) DeletePerson(ctx context.Context, sub string, before func(Summary) error) (int, error) {
	n := 0
	for p := dynamodb.NewQueryPaginator(s.DB, s.bySub(sub)); p.HasMorePages(); {
		out, err := p.NextPage(ctx)
		if err != nil {
			return n, fmt.Errorf("store: query: %w", err)
		}
		for _, item := range out.Items {
			r, err := decode[Summary](item)
			if err != nil {
				return n, err
			}
			if err := before(r); err != nil {
				return n, err
			}
			if _, err := s.DB.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: &s.Table, Key: key("REPORT#" + r.ID)}); err != nil {
				return n, fmt.Errorf("store: delete: %w", err)
			}
			n++
		}
	}
	return n, nil
}

// Block stops a person from sending reports; Unblock lets them again.
func (s *Store) Block(ctx context.Context, sub string) error {
	if _, err := s.DB.PutItem(ctx, &dynamodb.PutItemInput{TableName: &s.Table, Item: key("BLOCK#" + sub)}); err != nil {
		return fmt.Errorf("store: block: %w", err)
	}
	return nil
}

func (s *Store) Unblock(ctx context.Context, sub string) error {
	if _, err := s.DB.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: &s.Table, Key: key("BLOCK#" + sub)}); err != nil {
		return fmt.Errorf("store: unblock: %w", err)
	}
	return nil
}

func decode[T any](item map[string]types.AttributeValue) (T, error) {
	var v T
	if err := attributevalue.UnmarshalMap(item, &v); err != nil {
		return v, fmt.Errorf("store: decode: %w", err)
	}
	return v, nil
}

// Title is the first line of a note, cut to 200 characters.
func Title(note string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(note), "\n")
	if r := []rune(line); len(r) > 200 {
		line = string(r[:200])
	}
	return strings.TrimSpace(line)
}
