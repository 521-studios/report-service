// Package images keeps reports' screenshots in a private S3 bucket. The
// browser uploads with a presigned POST, so what arrives is whatever the
// uploader sent: every open checks the bytes again and signs the link with the
// type found there.
//
// Retention is two lifecycle rules, with no scheduled job: open/ expires after
// 365 days and closed/ after 90. Closing a report copies its image to closed/,
// which restarts the clock. The bucket must stay unversioned, or a delete
// would keep the old copy.
package images

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // for image.DecodeConfig
	_ "image/png"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

const (
	// MaxBytes caps one upload (the POST policy's content-length-range).
	MaxBytes = 5 << 20
	// maxPixels keeps a small file from filling the memory of whoever opens it.
	// The largest screen we send is 8K, 33 million.
	maxPixels = 50_000_000
	// UploadTTL is how long the form works. It can be used again until then,
	// so it is short.
	UploadTTL = 5 * time.Minute
	// Settled is how long after its report we wait for a picture. S3 checks the
	// form when an upload starts, so one can finish after the form has expired
	// (seen 100 s later, and stamped with its start). This allows it a minute.
	Settled = UploadTTL + time.Minute
	// DeleteWait is how long after someone's last report their pictures can be
	// deleted for good. One that landed later would have no record to find it by.
	// We know of no limit on how long one upload takes; an hour is a guess.
	DeleteWait = time.Hour
	linkTTL    = 5 * time.Minute

	// Open and Closed are the folders; the lifecycle rules are keyed on them.
	Open   = "open"
	Closed = "closed"
)

// days is how long the lifecycle rules (terraform) keep each folder's images.
var days = map[string]int{Open: 365, Closed: 90}

// Types are the image types a report may carry.
var Types = []string{"image/png", "image/jpeg"}

// ErrNotFound means there is no usable image: nothing arrived, or what did
// wasn't a still picture of one of Types.
var ErrNotFound = errors.New("images: not found")

type Store struct {
	client *s3.Client
	bucket string
}

func New(client *s3.Client, bucket string) *Store {
	return &Store{client: client, bucket: bucket}
}

// Upload is a form for one browser POST straight to S3.
type Upload struct {
	URL    string            `json:"url"`
	Fields map[string]string `json:"fields"`
}

// PresignUpload returns the form for report id's image. The declared type is
// only what S3 stores; Link never trusts it.
func (s *Store) PresignUpload(ctx context.Context, id, contentType string) (Upload, error) {
	req, err := s3.NewPresignClient(s.client).PresignPostObject(ctx, &s3.PutObjectInput{
		Bucket: &s.bucket,
		Key:    aws.String(Open + "/" + id),
	}, func(o *s3.PresignPostOptions) {
		o.Expires = UploadTTL
		o.Conditions = []any{
			[]any{"content-length-range", 1, MaxBytes},
			map[string]string{"Content-Type": contentType},
		}
	})
	if err != nil {
		return Upload{}, fmt.Errorf("images: presign upload: %w", err)
	}
	req.Values["Content-Type"] = contentType
	return Upload{URL: req.URL, Fields: req.Values}, nil
}

// Link is a short-lived link to an image, and the day S3 deletes the image.
type Link struct {
	URL       string
	DeletedOn string // 2027-04-06
	SHA256    string // of the file, in hex
}

// Link checks the image's bytes first. A file that isn't a still picture we
// take is deleted, and is ErrNotFound.
func (s *Store) Link(ctx context.Context, folder, id string) (Link, error) {
	key := folder + "/" + id
	data, found, modified, err := s.read(ctx, key)
	if err != nil {
		return Link{}, err
	}
	if found == "" {
		if err := s.delete(ctx, key); err != nil {
			return Link{}, err
		}
		return Link{}, ErrNotFound
	}
	req, err := s3.NewPresignClient(s.client).PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket:                     &s.bucket,
		Key:                        &key,
		ResponseContentType:        &found,
		ResponseContentDisposition: aws.String("inline"),
		ResponseCacheControl:       aws.String("private, no-store"),
	}, s3.WithPresignExpires(linkTTL))
	if err != nil {
		return Link{}, fmt.Errorf("images: presign link: %w", err)
	}
	// S3 counts whole days, then waits for the next midnight UTC.
	gone := modified.UTC().AddDate(0, 0, days[folder]+1)
	sum := sha256.Sum256(data)
	return Link{URL: req.URL, DeletedOn: gone.Format(time.DateOnly), SHA256: hex.EncodeToString(sum[:])}, nil
}

// Read returns an image and its type, and changes nothing. A file that isn't
// a still picture we take is ErrNotFound.
func (s *Store) Read(ctx context.Context, folder, id string) ([]byte, string, error) {
	data, found, _, err := s.read(ctx, folder+"/"+id)
	if err == nil && found == "" {
		err = ErrNotFound
	}
	return data, found, err
}

func (s *Store) read(ctx context.Context, key string) (data []byte, found string, modified time.Time, err error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key})
	if err != nil {
		return nil, "", time.Time{}, s.wrap("read", err)
	}
	defer out.Body.Close()
	if data, err = io.ReadAll(io.LimitReader(out.Body, MaxBytes)); err != nil {
		return nil, "", time.Time{}, fmt.Errorf("images: read: %w", err)
	}
	return data, stillType(data), aws.ToTime(out.LastModified), nil
}

// CopyToClosed starts the 90-day clock. The original stays until DeleteOpen,
// which runs only after the record points at the copy: a failure between the
// two leaves a spare, never a lost image.
func (s *Store) CopyToClosed(ctx context.Context, id string) error {
	_, err := s.client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:     &s.bucket,
		CopySource: aws.String(s.bucket + "/" + Open + "/" + id),
		Key:        aws.String(Closed + "/" + id),
	})
	if err != nil {
		return s.wrap("copy", err)
	}
	return nil
}

func (s *Store) DeleteOpen(ctx context.Context, id string) error {
	return s.delete(ctx, Open+"/"+id)
}

// DeleteAll removes the image from both folders.
func (s *Store) DeleteAll(ctx context.Context, id string) error {
	return errors.Join(s.delete(ctx, Open+"/"+id), s.delete(ctx, Closed+"/"+id))
}

func (s *Store) delete(ctx context.Context, key string) error {
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key}); err != nil {
		return fmt.Errorf("images: delete %s: %w", key, err)
	}
	return nil
}

func (s *Store) wrap(op string, err error) error {
	var missing *types.NoSuchKey
	var api smithy.APIError
	if errors.As(err, &missing) || errors.As(err, &api) && api.ErrorCode() == "NoSuchKey" {
		return ErrNotFound
	}
	return fmt.Errorf("images: %s: %w", op, err)
}

// stillType is the type of a still picture of a sane size, or "". Animation is
// refused because programs disagree about which frame to show: an admin could
// approve one picture, and the next reader open another.
func stillType(data []byte) string {
	size, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || size.Width*size.Height > maxPixels || format == "png" && animated(data) {
		return ""
	}
	return "image/" + format
}

// animated looks for an acTL chunk. After the 8-byte signature, a PNG is chunks
// of a 4-byte length, a 4-byte type, the data and a 4-byte checksum.
func animated(png []byte) bool {
	for rest := png[8:]; len(rest) >= 8; {
		if string(rest[4:8]) == "acTL" {
			return true
		}
		rest = rest[min(len(rest), 12+int(binary.BigEndian.Uint32(rest))):]
	}
	return false
}
