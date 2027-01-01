package blob

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// awsEndpoint is used when S3_ENDPOINT is empty; the region picks the host.
const awsEndpoint = "s3.amazonaws.com"

// Config says where objects are kept.
type Config struct {
	Endpoint        string // host[:port]
	Custom          bool   // not AWS: S3_ENDPOINT was set
	Region          string
	Bucket          string
	Prefix          string // "" or ending in "/"
	AccessKeyID     string // "" = the standard AWS credential chain
	SecretAccessKey string
	TLS             bool
	PathStyle       bool
}

// String omits the keys, so a Config is safe to log.
func (c Config) String() string {
	return fmt.Sprintf("endpoint=%s region=%s bucket=%s prefix=%q tls=%t pathStyle=%t", c.Endpoint, c.Region, c.Bucket, c.Prefix, c.TLS, c.PathStyle)
}

// FromEnv reads the S3_* variables. Errors name settings, never their values.
//
// S3_ENDPOINT is empty for AWS, else a URL or host:port. TLS follows the URL
// scheme, else S3_USE_TLS (default true). S3_PATH_STYLE defaults to true for a
// custom endpoint and false for AWS.
func FromEnv(getenv func(string) string) (Config, error) {
	c := Config{
		Region:          getenv("S3_REGION"),
		Bucket:          getenv("S3_BUCKET"),
		AccessKeyID:     getenv("S3_ACCESS_KEY_ID"),
		SecretAccessKey: getenv("S3_SECRET_ACCESS_KEY"),
		Endpoint:        awsEndpoint,
		TLS:             true,
	}
	var problems []string
	flag := func(name string, dst *bool) {
		if v := getenv(name); v != "" {
			b, err := strconv.ParseBool(v)
			if err != nil {
				problems = append(problems, name+" must be true or false")
				return
			}
			*dst = b
		}
	}
	if p := strings.Trim(getenv("S3_PREFIX"), "/"); p != "" {
		c.Prefix = p + "/"
	}
	if e := getenv("S3_ENDPOINT"); e != "" {
		c.Custom, c.PathStyle = true, true
		flag("S3_USE_TLS", &c.TLS)
		if strings.Contains(e, "://") {
			u, err := url.Parse(e)
			if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.Trim(u.Path, "/") != "" {
				problems = append(problems, "S3_ENDPOINT must be http(s)://host[:port] or host[:port]")
			} else {
				c.TLS, e = u.Scheme == "https", u.Host
			}
		}
		c.Endpoint = e
		c.Region = cmp.Or(c.Region, "us-east-1")
	} else {
		c.Region = cmp.Or(c.Region, getenv("AWS_REGION"), getenv("AWS_DEFAULT_REGION"))
		if c.Region == "" {
			problems = append(problems, "S3_REGION is not set (required for AWS)")
		}
	}
	flag("S3_PATH_STYLE", &c.PathStyle)
	if c.Bucket == "" {
		problems = append(problems, "S3_BUCKET is not set")
	}
	if c.AccessKeyID != "" && c.SecretAccessKey == "" {
		problems = append(problems, "S3_SECRET_ACCESS_KEY is not set, though S3_ACCESS_KEY_ID is")
	}
	if c.SecretAccessKey != "" && c.AccessKeyID == "" {
		problems = append(problems, "S3_ACCESS_KEY_ID is not set, though S3_SECRET_ACCESS_KEY is")
	}
	if len(problems) > 0 {
		return Config{}, errors.New("object storage: " + strings.Join(problems, "; ") + " (see .env.example and README.md)")
	}
	return c, nil
}
