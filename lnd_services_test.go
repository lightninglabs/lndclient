package lndclient

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/btcsuite/btclog/v2"
	"github.com/lightningnetwork/lnd/lnrpc"
	"github.com/lightningnetwork/lnd/lnrpc/verrpc"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockVersioner struct {
	version *verrpc.Version
	err     error
}

// RawClientWithMacAuth returns a context with the proper macaroon
// authentication, the default RPC timeout, and the raw client.
func (m *mockVersioner) RawClientWithMacAuth(
	parentCtx context.Context) (context.Context, time.Duration,
	verrpc.VersionerClient) {

	return parentCtx, 0, nil
}

func (m *mockVersioner) GetVersion(_ context.Context) (*verrpc.Version, error) {
	return m.version, m.err
}

// TestCheckVersionCompatibility makes sure the correct error is returned if an
// old lnd is connected that doesn't implement the version RPC, has an older
// version or if an lnd with not all subservers enabled is connected.
func TestCheckVersionCompatibility(t *testing.T) {
	// Make sure a version check against a node that doesn't implement the
	// version RPC always fails.
	unimplemented := &mockVersioner{
		err: status.Error(codes.Unimplemented, "missing"),
	}
	_, err := checkVersionCompatibility(unimplemented, &verrpc.Version{
		AppMajor: 0,
		AppMinor: 10,
		AppPatch: 0,
	})
	if err != ErrVersionCheckNotImplemented {
		t.Fatalf("unexpected error. got '%v' wanted '%v'", err,
			ErrVersionCheckNotImplemented)
	}

	// Next, make sure an older version than what we want is rejected.
	oldVersion := &mockVersioner{
		version: &verrpc.Version{
			AppMajor: 0,
			AppMinor: 10,
			AppPatch: 0,
		},
	}
	_, err = checkVersionCompatibility(oldVersion, &verrpc.Version{
		AppMajor: 0,
		AppMinor: 11,
		AppPatch: 0,
	})
	if err != ErrVersionIncompatible {
		t.Fatalf("unexpected error. got '%v' wanted '%v'", err,
			ErrVersionIncompatible)
	}

	// Finally, make sure we also get the correct error when trying to run
	// against an lnd that doesn't have all required build tags enabled.
	buildTagsMissing := &mockVersioner{
		version: &verrpc.Version{
			AppMajor:  0,
			AppMinor:  10,
			AppPatch:  0,
			BuildTags: []string{"dev", "lntest", "btcd", "signrpc"},
		},
	}
	_, err = checkVersionCompatibility(buildTagsMissing, &verrpc.Version{
		AppMajor:  0,
		AppMinor:  10,
		AppPatch:  0,
		BuildTags: []string{"signrpc", "walletrpc"},
	})
	if err != ErrBuildTagsMissing {
		t.Fatalf("unexpected error. got '%v' wanted '%v'", err,
			ErrVersionIncompatible)
	}
}

// TestUnsupportedVersionWarning makes sure a warning is logged if the connected
// lnd passes the version check requested by the caller but is older than the
// oldest version still supported by the lnd project.
func TestUnsupportedVersionWarning(t *testing.T) {
	testCases := []struct {
		name       string
		actual     *verrpc.Version
		expectWarn bool
	}{
		{
			name: "older than oldest supported version",
			actual: &verrpc.Version{
				AppMajor: oldestSupportedVersion.AppMajor,
				AppMinor: oldestSupportedVersion.AppMinor - 1,
				AppPatch: 3,
			},
			expectWarn: true,
		},
		{
			name:       "oldest supported version",
			actual:     oldestSupportedVersion,
			expectWarn: false,
		},
		{
			name: "newer than oldest supported version",
			actual: &verrpc.Version{
				AppMajor: oldestSupportedVersion.AppMajor,
				AppMinor: oldestSupportedVersion.AppMinor + 1,
				AppPatch: 0,
			},
			expectWarn: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Capture everything that is logged on warning level or
			// above for the duration of the test.
			var logOutput bytes.Buffer
			testLogger := btclog.NewSLogger(
				btclog.NewDefaultHandler(&logOutput),
			)
			testLogger.SetLevel(btclog.LevelWarn)

			oldLogger := log
			UseLogger(testLogger)
			t.Cleanup(func() {
				UseLogger(oldLogger)
			})

			// The caller explicitly accepts any version, so the
			// check itself must always succeed.
			client := &mockVersioner{version: tc.actual}
			version, err := checkVersionCompatibility(
				client, &verrpc.Version{},
			)
			require.NoError(t, err)
			require.Equal(t, tc.actual, version)

			if !tc.expectWarn {
				require.Empty(t, logOutput.String())

				return
			}

			require.Contains(t, logOutput.String(), "[WRN]")
			require.Contains(
				t, logOutput.String(),
				VersionStringShort(tc.actual),
			)
		})
	}
}

// TestLndVersionCheckComparison makes sure the version check comparison works
// correctly and considers all three version levels.
func TestLndVersionCheckComparison(t *testing.T) {
	actual := &verrpc.Version{
		AppMajor: 1,
		AppMinor: 2,
		AppPatch: 3,
	}
	testCases := []struct {
		name        string
		expectMajor uint32
		expectMinor uint32
		expectPatch uint32
		actual      *verrpc.Version
		expectedErr error
	}{
		{
			name:        "no expectation",
			expectMajor: 0,
			expectMinor: 0,
			expectPatch: 0,
			actual:      actual,
			expectedErr: nil,
		},
		{
			name:        "expect exact same version",
			expectMajor: 1,
			expectMinor: 2,
			expectPatch: 3,
			actual:      actual,
			expectedErr: nil,
		},
		{
			name:        "ignore patch if minor is bigger",
			expectMajor: 12,
			expectMinor: 9,
			expectPatch: 14,
			actual: &verrpc.Version{
				AppMajor: 12,
				AppMinor: 22,
				AppPatch: 0,
			},
			expectedErr: nil,
		},
		{
			name:        "all fields different",
			expectMajor: 3,
			expectMinor: 2,
			expectPatch: 1,
			actual:      actual,
			expectedErr: ErrVersionIncompatible,
		},
		{
			name:        "patch version different",
			expectMajor: 1,
			expectMinor: 2,
			expectPatch: 4,
			actual:      actual,
			expectedErr: ErrVersionIncompatible,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := AssertVersionCompatible(
				tc.actual, &verrpc.Version{
					AppMajor: tc.expectMajor,
					AppMinor: tc.expectMinor,
					AppPatch: tc.expectPatch,
				},
			)
			if err != tc.expectedErr {
				t.Fatalf("unexpected error, got '%v' wanted "+
					"'%v'", err, tc.expectedErr)
			}
		})
	}
}

// lockLNDMock is a mock lightning client which mocks calls to getinfo to
// determine the unlocked state of lnd.
type lockLNDMock struct {
	lnrpc.LightningClient
	StateClient

	callCount int
	errors    []error
	stateErr  error
	states    []WalletState
}

// GetInfo mocks a call to getinfo, using our call count to get the error for
// this call as the index in our pre-set error slice.
func (l *lockLNDMock) GetInfo(ctx context.Context, _ *lnrpc.GetInfoRequest,
	_ ...grpc.CallOption) (*lnrpc.GetInfoResponse, error) {

	// Our actual call would use ctx, so add a panic to reflect that.
	if ctx == nil {
		panic("nil context for getinfo")
	}

	err := l.errors[l.callCount]

	l.callCount++

	return &lnrpc.GetInfoResponse{
		Chains: []*lnrpc.Chain{{}},
		Color:  "#112233",
	}, err
}

func (l *lockLNDMock) SubscribeState(context.Context) (chan WalletState,
	chan error, error) {

	if l.stateErr != nil {
		return nil, nil, l.stateErr
	}

	stateChan := make(chan WalletState, 1)
	errChan := make(chan error, 1)

	go func() {
		for _, state := range l.states {
			stateChan <- state

			// If this is the final state, no more states will be
			// sent to us and we can close the subscription.
			if state == WalletStateServerActive {
				close(stateChan)
				close(errChan)

				return
			}
		}
	}()

	return stateChan, errChan, nil
}

func newLockLndMock(errors []error, stateErr error,
	states []WalletState) *lockLNDMock {

	return &lockLNDMock{
		errors:   errors,
		stateErr: stateErr,
		states:   states,
	}
}

// TestGetLndInfo tests our logic for querying lnd for information in the case
// where we wait for the wallet to unlock, and when we fail fast.
func TestGetLndInfo(t *testing.T) {
	// A short-lived context for the case where the state we're waiting
	// for is never reached.
	timeoutCtx, cancel := context.WithTimeout(
		context.Background(), 50*time.Millisecond,
	)
	defer cancel()

	var (
		ctx       = context.Background()
		nonNilErr = errors.New("failed")
		unlockErr = status.Error(codes.Unimplemented, "unimpl")
	)

	tests := []struct {
		name         string
		context      context.Context
		waitUnlocked bool
		waitServer   bool
		stateErr     error
		states       []WalletState
		errors       []error
		expected     error
	}{
		{
			name:    "no error",
			context: ctx,
			errors:  []error{nil},
			states: []WalletState{
				WalletStateWaitingToStart,
				WalletStateLocked,
				WalletStateUnlocked,
				WalletStateRPCActive,
			},
			expected: nil,
		},
		{
			name: "nil context",
			errors: []error{
				nil,
			},
			states: []WalletState{
				WalletStateRPCActive,
			},
			expected: nil,
		},
		{
			name:     "do not wait for unlock",
			errors:   []error{unlockErr},
			expected: unlockErr,
		},
		{
			name:         "wait for unlock",
			waitUnlocked: true,
			errors:       []error{nil},
			states: []WalletState{
				WalletStateRPCActive,
			},
			expected: nil,
		},
		{
			name:       "wait for server active",
			waitServer: true,
			errors:     []error{nil},
			states: []WalletState{
				WalletStateLocked,
				WalletStateUnlocked,
				WalletStateRPCActive,
				WalletStateServerActive,
			},
			expected: nil,
		},
		{
			// The server active state is never reached, so we
			// must not return at RPC active and instead run into
			// the context being canceled.
			name:       "server active not reached",
			context:    timeoutCtx,
			waitServer: true,
			states: []WalletState{
				WalletStateUnlocked,
				WalletStateRPCActive,
			},
			expected: context.DeadlineExceeded,
		},
		{
			name:         "lnd down",
			waitUnlocked: true,
			stateErr:     context.DeadlineExceeded,
			expected:     context.DeadlineExceeded,
		},
		{
			name:         "other error",
			waitUnlocked: true,
			errors:       []error{nonNilErr},
			states: []WalletState{
				WalletStateRPCActive,
			},
			expected: nonNilErr,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mock := newLockLndMock(
				test.errors, test.stateErr, test.states,
			)

			_, err := getLndInfo(
				test.context, mock, "readonlymac", mock,
				test.waitUnlocked, test.waitServer,
			)

			if test.expected == nil {
				require.NoError(t, err)
			} else {
				require.Error(t, err)

				// Error might be wrapped.
				require.ErrorIs(t, err, test.expected)
			}
		})
	}
}

// TestCustomMacaroonHex tests that the macaroon pouch properly takes in a
// macaroon provided in hex string format.
func TestCustomMacaroonHex(t *testing.T) {
	dummyMacStr := "0201047465737402067788991234560000062052d26ed139ea5af8" +
		"3e675500c4ccb2471f62191b745bab820f129e5588a255d2"

	// Test that MacaroonPouch adds the macaroon hex string properly.
	macaroons, err := newMacaroonPouch(
		"", "", dummyMacStr,
	)
	require.NoError(t, err)

	require.Equal(
		t, macaroons[InvoiceServiceMac], serializedMacaroon(dummyMacStr),
		"macaroon hex string not set correctly",
	)

	// If both CustomMacaroonHex and MacaroonDir are set, creating
	// NewLndServices should fail.
	testCfg := &LndServicesConfig{
		MacaroonDir:       "/testdir",
		CustomMacaroonHex: dummyMacStr,
	}

	_, err = NewLndServices(testCfg)
	require.Error(t, err, "must set only one")
}

// TestIsChainNotifierStartingErr ensures we correctly detect the startup lag
// error returned by lnd v0.20.0-rc3+.
func TestIsChainNotifierStartingErr(t *testing.T) {
	t.Parallel()

	require.True(t, isChainNotifierStartingErr(
		status.Error(codes.Unavailable, chainNotifierStartupMessage),
	))

	require.True(t, isChainNotifierStartingErr(
		status.Error(codes.Unknown, chainNotifierStartupMessage),
	))

	require.True(t, isChainNotifierStartingErr(
		status.Error(codes.Unavailable, "some other error"),
	))

	require.False(t, isChainNotifierStartingErr(nil))

	require.False(t, isChainNotifierStartingErr(
		status.Error(codes.Unknown, "some other error"),
	))
}
