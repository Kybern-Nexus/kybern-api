package publiccache_test

import (
	"context"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/gateway/publiccache"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
)

func TestPublicCacheAcrossGatewayInstancesAgainstRedis(t *testing.T) {
	redis := integration.NewRedis(t)
	first, err := publiccache.NewRedisStore(redis.NewClient(t))
	if err != nil {
		t.Fatalf("first store: %v", err)
	}
	second, err := publiccache.NewRedisStore(redis.NewClient(t))
	if err != nil {
		t.Fatalf("second store: %v", err)
	}
	ctx := context.Background()
	hash := publiccache.HashKey("profile:v1")

	miss, found, err := first.Lookup(ctx, publiccache.GroupProfile, hash)
	if err != nil || found || miss.Generation != 0 {
		t.Fatalf("initial lookup = %+v found=%t err=%v", miss, found, err)
	}
	stored, err := first.Put(ctx, publiccache.GroupProfile, hash, miss.Generation, []byte("version-one"), time.Minute)
	if err != nil || !stored {
		t.Fatalf("initial put stored=%t err=%v", stored, err)
	}
	hit, found, err := second.Lookup(ctx, publiccache.GroupProfile, hash)
	if err != nil || !found || string(hit.Payload) != "version-one" {
		t.Fatalf("cross-instance hit = %+v found=%t err=%v", hit, found, err)
	}

	if err := second.Invalidate(ctx, publiccache.GroupProfile); err != nil {
		t.Fatalf("invalidate: %v", err)
	}
	next, found, err := first.Lookup(ctx, publiccache.GroupProfile, hash)
	if err != nil || found || next.Generation != 1 {
		t.Fatalf("post-invalidation lookup = %+v found=%t err=%v", next, found, err)
	}
	stored, err = first.Put(ctx, publiccache.GroupProfile, hash, miss.Generation, []byte("stale"), time.Minute)
	if err != nil || stored {
		t.Fatalf("stale write stored=%t err=%v", stored, err)
	}
	stored, err = first.Put(ctx, publiccache.GroupProfile, hash, next.Generation, []byte("short-lived"), 40*time.Millisecond)
	if err != nil || !stored {
		t.Fatalf("current write stored=%t err=%v", stored, err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		_, found, err = second.Lookup(ctx, publiccache.GroupProfile, hash)
		if err != nil {
			t.Fatalf("TTL lookup: %v", err)
		}
		if !found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("cache entry did not expire within bounded TTL")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
