//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type updateServiceCacheStub struct {
	data string
}

func (s *updateServiceCacheStub) GetUpdateInfo(context.Context) (string, error) {
	if s.data == "" {
		return "", errors.New("cache miss")
	}
	return s.data, nil
}

func (s *updateServiceCacheStub) SetUpdateInfo(_ context.Context, data string, _ time.Duration) error {
	s.data = data
	return nil
}

type updateServiceGitHubClientStub struct {
	release        *GitHubRelease
	recentReleases []*GitHubRelease
	recentErr      error
}

func (s *updateServiceGitHubClientStub) FetchLatestRelease(context.Context, string) (*GitHubRelease, error) {
	return s.release, nil
}

func (s *updateServiceGitHubClientStub) FetchRecentReleases(context.Context, string, int) ([]*GitHubRelease, error) {
	return s.recentReleases, s.recentErr
}

func (s *updateServiceGitHubClientStub) DownloadFile(context.Context, string, string, int64) error {
	panic("DownloadFile should not be called when no update is available")
}

func (s *updateServiceGitHubClientStub) FetchChecksumFile(context.Context, string) ([]byte, error) {
	panic("FetchChecksumFile should not be called when no update is available")
}

func TestUpdateServicePerformUpdateNoUpdateReturnsSentinel(t *testing.T) {
	svc := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{
			release: &GitHubRelease{
				TagName: "v0.1.132",
				Name:    "v0.1.132",
			},
		},
		"0.1.132",
		"release",
	)

	err := svc.PerformUpdate(context.Background())

	require.Error(t, err)
	require.True(t, errors.Is(err, ErrNoUpdateAvailable))
	require.ErrorIs(t, err, ErrNoUpdateAvailable)
}

func TestCompareVersionsUsesNumericCoreForCustomBuilds(t *testing.T) {
	t.Parallel()

	require.Equal(t, 0, compareVersions("v0.1.172-tokenpro-hkd-code", "0.1.172"))
	require.Equal(t, 1, compareVersions("0.1.173-tokenpro", "0.1.172"))
	require.Equal(t, -1, compareVersions("0.1.171-tokenpro", "0.1.172"))
	require.Equal(t, 1, compareVersions("TokenPro-R28", "0.2.0"))
	require.Equal(t, 1, compareVersions("TokenPro-R28", "0.2.2"))
	require.Equal(t, 1, compareVersions("TokenPro-R28", "0.2.4"))
	require.Equal(t, 1, compareVersions("TokenPro-R28", "0.2.16"))
	require.Equal(t, 1, compareVersions("TokenPro-R28", "0.2.17"))
	require.Equal(t, 1, compareVersions("TokenPro-R28", "0.2.19"))
	require.Equal(t, 1, compareVersions("TokenPro-R28", "0.2.20"))
	require.Equal(t, 1, compareVersions("TokenPro-R28", "0.2.21"))
	require.Equal(t, 1, compareVersions("TokenPro-R28", "0.2.22"))
	require.Equal(t, 1, compareVersions("TokenPro-R28", "0.2.23"))
	require.Equal(t, 0, compareVersions("TokenPro-R28", tokenProUpstreamVersion))
	require.Equal(t, -1, compareVersions("TokenPro-R28-v0.2.28", "0.2.29"))
	require.Equal(t, 1, compareVersions("TokenPro-R28", "0.1.185"))
	require.Equal(t, 0, compareVersions("0.2.17-tp.84", "0.2.17"))
	require.Equal(t, -1, compareVersions("0.2.17-tp.84", "0.2.18"))
	require.Equal(t, 0, compareVersions("0.2.18-tp.1", "0.2.18"))
	require.Equal(t, 0, compareVersions("0.2.19-tp.1", "0.2.19"))
	require.Equal(t, 0, compareVersions("0.2.20-tp.1", "0.2.20"))
	require.Equal(t, 0, compareVersions("0.2.21-tp.1", "0.2.21"))
	require.Equal(t, 0, compareVersions("0.2.22-tp.1", "0.2.22"))
	require.Equal(t, 1, compareVersions("0.2.22-tp.1", "0.2.21"))
	require.Equal(t, 0, compareVersions("0.2.23-tp.1", "0.2.23"))
	require.Equal(t, 1, compareVersions("0.2.23-tp.1", "0.2.22"))
}

func TestUpdateServiceReportsTokenProUpstreamVersion(t *testing.T) {
	svc := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{release: &GitHubRelease{TagName: "v0.2.16", Name: "v0.2.16"}},
		"TokenPro-R78-v0.2.16",
		"release",
	)

	info, err := svc.CheckUpdate(context.Background(), true)

	require.NoError(t, err)
	require.Equal(t, "TokenPro-R78-v0.2.16", info.CurrentVersion)
	require.Equal(t, "0.2.16", info.CurrentUpstreamVersion)
	require.Equal(t, "0.2.16", info.LatestVersion)
	require.False(t, info.HasUpdate)
}

func TestUpdateServiceTokenProSemverMatchesUpstream(t *testing.T) {
	current := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{release: &GitHubRelease{TagName: "v0.2.17", Name: "v0.2.17"}},
		"0.2.17-tp.84",
		"release",
	)
	info, err := current.CheckUpdate(context.Background(), true)
	require.NoError(t, err)
	require.Equal(t, "0.2.17-tp.84", info.CurrentVersion)
	require.Equal(t, "0.2.17", info.CurrentUpstreamVersion)
	require.Equal(t, "0.2.17", info.LatestVersion)
	require.False(t, info.HasUpdate)

	newer := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{release: &GitHubRelease{TagName: "v0.2.18", Name: "v0.2.18"}},
		"0.2.17-tp.84",
		"release",
	)
	info, err = newer.CheckUpdate(context.Background(), true)
	require.NoError(t, err)
	require.Equal(t, "0.2.17", info.CurrentUpstreamVersion)
	require.Equal(t, "0.2.18", info.LatestVersion)
	require.True(t, info.HasUpdate)
}

func TestUpdateServiceNonSemverBuildUsesUpstreamBaseline(t *testing.T) {
	svc := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{release: &GitHubRelease{TagName: "v" + tokenProUpstreamVersion, Name: "v" + tokenProUpstreamVersion}},
		"vPR7-a34e450",
		"release",
	)
	info, err := svc.CheckUpdate(context.Background(), true)
	require.NoError(t, err)
	require.Equal(t, "vPR7-a34e450", info.CurrentVersion)
	require.Equal(t, tokenProUpstreamVersion, info.CurrentUpstreamVersion)
	require.False(t, info.HasUpdate)

	plain := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{release: &GitHubRelease{TagName: "v" + tokenProUpstreamVersion, Name: "v" + tokenProUpstreamVersion}},
		"PR7-a34e450",
		"release",
	)
	info, err = plain.CheckUpdate(context.Background(), true)
	require.NoError(t, err)
	require.Equal(t, tokenProUpstreamVersion, info.CurrentUpstreamVersion)
	require.False(t, info.HasUpdate)
}

func TestUpdateServiceReportsEmbeddedTokenProUpstreamVersion(t *testing.T) {
	svc := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{release: &GitHubRelease{TagName: "v0.2.10", Name: "v0.2.10"}},
		"TokenPro-R74-v0.2.10",
		"release",
	)

	info, err := svc.CheckUpdate(context.Background(), true)

	require.NoError(t, err)
	require.Equal(t, "0.2.10", info.CurrentUpstreamVersion)
	require.Equal(t, "0.2.10", info.LatestVersion)
	require.False(t, info.HasUpdate)
}

func newRollbackTestService(current string, releases []*GitHubRelease) *UpdateService {
	return NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{recentReleases: releases},
		current,
		"release",
	)
}

func TestUpdateServiceListRollbackVersionsFiltersAndCaps(t *testing.T) {
	releases := []*GitHubRelease{
		{TagName: "v0.1.148", PublishedAt: "2026-07-09T00:00:00Z"},                       // newer than current: excluded
		{TagName: "v0.1.147", PublishedAt: "2026-07-08T00:00:00Z"},                       // current: excluded
		{TagName: "v0.1.146-rc1", PublishedAt: "2026-07-07T12:00:00Z", Prerelease: true}, // prerelease: excluded
		{TagName: "v0.1.146", PublishedAt: "2026-07-07T00:00:00Z"},
		{TagName: "v0.1.145", PublishedAt: "2026-07-06T00:00:00Z", Draft: true}, // draft: excluded
		{TagName: "v0.1.144", PublishedAt: "2026-07-05T00:00:00Z"},
		{TagName: "v0.1.144", PublishedAt: "2026-07-05T00:00:00Z"}, // duplicate: excluded
		{TagName: "v0.1.143", PublishedAt: "2026-07-04T00:00:00Z"},
		{TagName: "v0.1.142", PublishedAt: "2026-07-03T00:00:00Z"}, // beyond cap of 3: excluded
	}
	svc := newRollbackTestService("0.1.147", releases)

	versions, err := svc.ListRollbackVersions(context.Background())

	require.NoError(t, err)
	require.Len(t, versions, 3)
	require.Equal(t, "0.1.146", versions[0].Version)
	require.Equal(t, "0.1.144", versions[1].Version)
	require.Equal(t, "0.1.143", versions[2].Version)
}

func TestUpdateServiceListRollbackVersionsSortsUnorderedInput(t *testing.T) {
	releases := []*GitHubRelease{
		{TagName: "v0.1.144"},
		{TagName: "v0.1.146"},
		{TagName: "v0.1.145"},
	}
	svc := newRollbackTestService("0.1.147", releases)

	versions, err := svc.ListRollbackVersions(context.Background())

	require.NoError(t, err)
	require.Len(t, versions, 3)
	require.Equal(t, "0.1.146", versions[0].Version)
	require.Equal(t, "0.1.145", versions[1].Version)
	require.Equal(t, "0.1.144", versions[2].Version)
}

func TestUpdateServiceListRollbackVersionsEmptyWhenNoneOlder(t *testing.T) {
	releases := []*GitHubRelease{
		{TagName: "v0.1.147"},
		{TagName: "v0.1.148"},
	}
	svc := newRollbackTestService("0.1.147", releases)

	versions, err := svc.ListRollbackVersions(context.Background())

	require.NoError(t, err)
	require.Empty(t, versions)
}

func TestUpdateServiceListRollbackVersionsPropagatesFetchError(t *testing.T) {
	svc := NewUpdateService(
		&updateServiceCacheStub{},
		&updateServiceGitHubClientStub{recentErr: errors.New("github unavailable")},
		"0.1.147",
		"release",
	)

	_, err := svc.ListRollbackVersions(context.Background())

	require.Error(t, err)
	require.Contains(t, err.Error(), "github unavailable")
}

func TestUpdateServiceRollbackToVersionRejectsDisallowedTargets(t *testing.T) {
	releases := []*GitHubRelease{
		{TagName: "v0.1.148"},
		{TagName: "v0.1.147"},
		{TagName: "v0.1.146"},
		{TagName: "v0.1.145"},
		{TagName: "v0.1.144"},
		{TagName: "v0.1.143"},
		{TagName: "v0.1.142"},
	}
	svc := newRollbackTestService("0.1.147", releases)

	for _, target := range []string{
		"",         // empty
		"0.1.147",  // current version
		"v0.1.147", // current version with prefix
		"0.1.148",  // newer than current
		"0.1.142",  // older than the 3 most recent
		"9.9.9",    // nonexistent
	} {
		err := svc.RollbackToVersion(context.Background(), target)
		require.ErrorIs(t, err, ErrRollbackVersionNotAllowed, "target %q should be rejected", target)
	}
}

func TestUpdateServiceRollbackToVersionAcceptsVPrefix(t *testing.T) {
	// No platform asset in the release: the target passes the allowlist check
	// and fails later at asset lookup, proving the version itself was accepted.
	releases := []*GitHubRelease{
		{TagName: "v0.1.147"},
		{TagName: "v0.1.146"},
	}
	svc := newRollbackTestService("0.1.147", releases)

	err := svc.RollbackToVersion(context.Background(), "v0.1.146")

	require.Error(t, err)
	require.NotErrorIs(t, err, ErrRollbackVersionNotAllowed)
	require.Contains(t, err.Error(), "no compatible release found")
}
