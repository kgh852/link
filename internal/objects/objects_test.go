package objects_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/google/uuid"

	"github.com/kgh852/link/internal/objects"
)

const (
	mib        = 1 << 20
	testBucket = "link-test"
)

func testEndpoint(t *testing.T) string {
	t.Helper()
	endpoint := os.Getenv("LINK_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("LINK_TEST_S3_ENDPOINT not set")
	}
	return endpoint
}

func sharedBucket(t *testing.T, endpoint string) *s3.Client {
	t.Helper()
	client := objects.NewClient(objects.Options{Endpoint: endpoint, Region: "us-east-1", AccessKey: "a", SecretKey: "b", PathStyle: true})
	_, err := client.CreateBucket(t.Context(), &s3.CreateBucketInput{Bucket: aws.String(testBucket)})
	var owned *types.BucketAlreadyOwnedByYou
	var exists *types.BucketAlreadyExists
	if err != nil && !errors.As(err, &owned) && !errors.As(err, &exists) {
		t.Fatal(err)
	}
	return client
}

func setup(t *testing.T) (*objects.Bucket, *s3.Client, string) {
	t.Helper()
	client := sharedBucket(t, testEndpoint(t))
	return objects.New(client, testBucket, objects.Upload{PartSize: 16 * mib, Concurrency: 2}), client, uuid.NewString() + "/"
}

func get(t *testing.T, c *s3.Client, bucket, key string) ([]byte, string) {
	t.Helper()
	out, err := c.GetObject(t.Context(), &s3.GetObjectInput{Bucket: &bucket, Key: &key})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = out.Body.Close() }()
	data, err := io.ReadAll(out.Body)
	if err != nil {
		t.Fatal(err)
	}
	return data, aws.ToString(out.ContentType)
}

func exists(t *testing.T, c *s3.Client, bucket, key string) bool {
	t.Helper()
	_, err := c.HeadObject(t.Context(), &s3.HeadObjectInput{Bucket: &bucket, Key: &key})
	return err == nil
}

func TestPutSmallObject(t *testing.T) {
	b, c, prefix := setup(t)

	if err := b.Put(t.Context(), prefix+"a/b.txt", strings.NewReader("hello"), "text/plain; charset=utf-8"); err != nil {
		t.Fatal(err)
	}

	data, contentType := get(t, c, testBucket, prefix+"a/b.txt")
	if string(data) != "hello" || contentType != "text/plain; charset=utf-8" {
		t.Errorf("got %q (%s)", data, contentType)
	}
}

func TestPutStreamsLargeObjectInParts(t *testing.T) {
	b, c, prefix := setup(t)
	want := bytes.Repeat([]byte("0123456789abcdef"), 40*mib/16)

	if err := b.Put(t.Context(), prefix+"big", io.MultiReader(bytes.NewReader(want)), "application/octet-stream"); err != nil {
		t.Fatal(err)
	}

	data, _ := get(t, c, testBucket, prefix+"big")
	if !bytes.Equal(data, want) {
		t.Errorf("stored %d bytes, want %d identical bytes", len(data), len(want))
	}
}

type failingReader struct {
	r   io.Reader
	err error
}

func (f failingReader) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if errors.Is(err, io.EOF) {
		return n, f.err
	}
	return n, err
}

var errStream = errors.New("stream broke")

func TestPutFailureKeepsCauseAndLeavesNothing(t *testing.T) {
	b, c, prefix := setup(t)
	body := failingReader{r: bytes.NewReader(make([]byte, 20*mib)), err: errStream}

	err := b.Put(t.Context(), prefix+"broken", body, "application/octet-stream")

	if !errors.Is(err, errStream) {
		t.Fatalf("err = %v, want it to wrap the reader's error", err)
	}
	if exists(t, c, testBucket, prefix+"broken") {
		t.Error("failed upload left an object")
	}
	uploads, err := c.ListMultipartUploads(t.Context(), &s3.ListMultipartUploadsInput{Bucket: aws.String(testBucket), Prefix: aws.String(prefix)})
	if err != nil {
		t.Fatal(err)
	}
	if len(uploads.Uploads) != 0 {
		t.Errorf("%d multipart uploads left open", len(uploads.Uploads))
	}
}

func TestDelete(t *testing.T) {
	b, c, prefix := setup(t)
	if err := b.Put(t.Context(), prefix+"gone", strings.NewReader("x"), "text/plain"); err != nil {
		t.Fatal(err)
	}

	if err := b.Delete(t.Context(), prefix+"gone"); err != nil {
		t.Fatal(err)
	}
	if exists(t, c, testBucket, prefix+"gone") {
		t.Error("object still there")
	}
	if err := b.Delete(t.Context(), prefix+"never-existed"); err != nil {
		t.Errorf("deleting a missing key: %v", err)
	}
}

func TestGetStreamsWhatWasStored(t *testing.T) {
	b, _, prefix := setup(t)
	want := bytes.Repeat([]byte("0123456789abcdef"), 40*mib/16)
	if err := b.Put(t.Context(), prefix+"multi", bytes.NewReader(want), "application/octet-stream"); err != nil {
		t.Fatal(err)
	}

	body, err := b.Get(t.Context(), prefix+"multi")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = body.Close() }()
	got, err := io.ReadAll(body)
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("read %d bytes, err %v, want %d identical bytes", len(got), err, len(want))
	}
}

func TestGetMissingObject(t *testing.T) {
	b, _, prefix := setup(t)

	if _, err := b.Get(t.Context(), prefix+"nope"); err == nil {
		t.Error("want an error for a missing key")
	}
}
