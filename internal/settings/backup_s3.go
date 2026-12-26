package settings

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func s3Client(location, credentialsConfig S3Config) *s3.Client {
	return s3.New(s3.Options{Region: location.Region, BaseEndpoint: optionalEndpoint(location.Endpoint), UsePathStyle: location.PathStyle, Credentials: credentials.NewStaticCredentialsProvider(credentialsConfig.AccessKey, credentialsConfig.SecretKey, ""), HTTPClient: &http.Client{Timeout: 8 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, RetryMaxAttempts: 2})
}
func optionalEndpoint(s string) *string {
	if s == "" {
		return nil
	}
	return aws.String(s)
}
func objectKey(v Backup) string {
	prefix := strings.Trim(v.Remote.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	return prefix + v.Filename
}
func (b *Backups) upload(ctx context.Context, v Backup, credentialsConfig S3Config) error {
	f, err := os.Open(filepath.Join(b.dir, v.Filename))
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = s3Client(*v.Remote, credentialsConfig).PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(v.Remote.Bucket), Key: aws.String(objectKey(v)), Body: f, ContentType: aws.String("application/octet-stream")})
	if err != nil {
		return s3BackupError("upload", err)
	}
	return nil
}
func (b *Backups) deleteRemote(ctx context.Context, v Backup, credentialsConfig S3Config) error {
	// Bound the whole operation, including SDK retries. Only uploads need
	// the longer transport timeout for streaming large archive bodies.
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, err := s3Client(*v.Remote, deletionCredentials(*v.Remote, credentialsConfig)).DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(v.Remote.Bucket), Key: aws.String(objectKey(v))})
	if err != nil {
		return s3BackupError("delete", err)
	}
	return nil
}

// Service response bodies can echo credentials and must not enter schedule logs.
func s3BackupError(operation string, err error) error {
	var response interface{ HTTPStatusCode() int }
	if errors.As(err, &response) {
		return fmt.Errorf("S3 %s returned HTTP %d", operation, response.HTTPStatusCode())
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("S3 %s interrupted", operation)
	}
	return fmt.Errorf("S3 %s request failed", operation)
}

// Never send newly configured credentials to a previous storage endpoint.
func deletionCredentials(location, current S3Config) S3Config {
	if location.Endpoint == current.Endpoint && location.Region == current.Region && location.Bucket == current.Bucket && current.SecretKey != "" {
		return current
	}
	return location
}
