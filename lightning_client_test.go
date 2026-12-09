package lndclient

import (
	"context"
	"errors"
	"testing"
	"time"

	invpkg "github.com/lightningnetwork/lnd/invoices"
	"github.com/lightningnetwork/lnd/lnrpc"
	"github.com/lightningnetwork/lnd/lnrpc/invoicesrpc"
	"github.com/lightningnetwork/lnd/lntypes"
	"github.com/lightningnetwork/lnd/lnwire"
	"github.com/lightningnetwork/lnd/routing/route"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

// addInvoiceArg records the args used in a call to mockRPCClient.AddInvoice.
type addInvoiceArg struct {
	in   *lnrpc.Invoice
	opts []grpc.CallOption
}

type mockDecodePayReqRPCClient struct {
	lnrpc.LightningClient

	request  *lnrpc.PayReqString
	response *lnrpc.PayReq
}

func (m *mockDecodePayReqRPCClient) DecodePayReq(_ context.Context,
	request *lnrpc.PayReqString, _ ...grpc.CallOption) (*lnrpc.PayReq,
	error) {

	m.request = request

	return m.response, nil
}

// TestLightningClientDecodePaymentRequestExpiresAt ensures that the relative
// expiry returned by lnd is converted to an absolute expiration time.
func TestLightningClientDecodePaymentRequestExpiresAt(t *testing.T) {
	t.Parallel()

	timestamp := time.Unix(1_700_000_000, 0)
	expiry := 90 * time.Minute
	paymentHash := lntypes.Hash{1, 2, 3}
	destination := route.Vertex{2}
	encoded := "test invoice"

	mock := &mockDecodePayReqRPCClient{
		response: &lnrpc.PayReq{
			Destination: destination.String(),
			PaymentHash: paymentHash.String(),
			Timestamp:   timestamp.Unix(),
			Expiry:      int64(expiry.Seconds()),
		},
	}
	client := &lightningClient{
		client:  mock,
		timeout: time.Second,
	}

	request, err := client.DecodePaymentRequest(t.Context(), encoded)
	require.NoError(t, err)
	require.Equal(t, encoded, mock.request.PayReq)
	require.Equal(t, timestamp, request.Timestamp)
	require.Equal(t, timestamp.Add(expiry), request.ExpiresAt)
}

// mockRPCClient implements lnrpc.LightningClient with dynamic method
// implementations and call spying.
type mockRPCClient struct {
	lnrpc.LightningClient

	addInvoice func(in *lnrpc.Invoice, opts ...grpc.CallOption) (
		*lnrpc.AddInvoiceResponse, error)
	addInvoiceArgs []addInvoiceArg
}

func (m *mockRPCClient) AddInvoice(ctx context.Context, in *lnrpc.Invoice,
	opts ...grpc.CallOption) (*lnrpc.AddInvoiceResponse, error) {

	m.addInvoiceArgs = append(m.addInvoiceArgs, addInvoiceArg{
		in:   in,
		opts: opts,
	})

	return m.addInvoice(in, opts...)
}

// assertAddInvoiceArgs verifies the recorded AddInvoice RPC calls.
func assertAddInvoiceArgs(t *testing.T, want, got []addInvoiceArg) {
	t.Helper()

	require.Len(t, got, len(want))

	for i := range want {
		require.Equal(t, want[i].opts, got[i].opts)
		require.Equal(t, want[i].in.Memo, got[i].in.Memo)
		require.Equal(t, want[i].in.RPreimage, got[i].in.RPreimage)
		require.Equal(t, want[i].in.RHash, got[i].in.RHash)
		require.Equal(t, want[i].in.ValueMsat, got[i].in.ValueMsat)
		require.Equal(
			t, want[i].in.DescriptionHash,
			got[i].in.DescriptionHash,
		)
		require.Equal(t, want[i].in.Expiry, got[i].in.Expiry)
		require.Equal(
			t, want[i].in.FallbackAddr, got[i].in.FallbackAddr,
		)
		require.Equal(
			t, want[i].in.CltvExpiry, got[i].in.CltvExpiry,
		)
		require.Equal(t, want[i].in.Private, got[i].in.Private)
		require.Equal(t, want[i].in.IsAmp, got[i].in.IsAmp)
		require.Equal(t, want[i].in.IsBlinded, got[i].in.IsBlinded)

		if want[i].in.BlindedPathConfig == nil {
			require.Nil(t, got[i].in.BlindedPathConfig)
		} else {
			require.Equal(
				t, want[i].in.BlindedPathConfig,
				got[i].in.BlindedPathConfig,
			)
		}

		if len(want[i].in.RouteHints) == 0 {
			require.Empty(t, got[i].in.RouteHints)
			continue
		}

		require.Equal(t, want[i].in.RouteHints, got[i].in.RouteHints)
	}
}

// TestLightningClientAddInvoice ensures that adding an invoice via
// lightningClient is completed as expected.
func TestLightningClientAddInvoice(t *testing.T) {
	// Define constants / fixtures.
	var validPreimage lntypes.Preimage
	copy(validPreimage[:], "valid preimage")
	var validRHash lntypes.Hash
	copy(validRHash[:], "valid hash")
	validRouteHints := testInvoiceRouteHints()
	validRPCRouteHints := testRPCRouteHints(t)

	validAddInvoiceData := &invoicesrpc.AddInvoiceData{
		Memo:            "fake memo",
		Preimage:        &validPreimage,
		Value:           lnwire.MilliSatoshi(500000),
		DescriptionHash: []byte("fake 32 byte hash"),
		Expiry:          123,
		CltvExpiry:      456,
	}

	validInvoice := &lnrpc.Invoice{
		Memo:            validAddInvoiceData.Memo,
		RPreimage:       validAddInvoiceData.Preimage[:],
		ValueMsat:       int64(validAddInvoiceData.Value),
		DescriptionHash: validAddInvoiceData.DescriptionHash,
		Expiry:          validAddInvoiceData.Expiry,
		CltvExpiry:      validAddInvoiceData.CltvExpiry,
	}

	validPayReq := "a valid pay req"
	validResp := &lnrpc.AddInvoiceResponse{
		RHash:          validRHash[:],
		PaymentRequest: validPayReq,
	}

	validAddInvoiceArgs := []addInvoiceArg{
		{in: validInvoice},
	}

	validAddInvoice := func(in *lnrpc.Invoice, opts ...grpc.CallOption) (
		*lnrpc.AddInvoiceResponse, error) {

		return validResp, nil
	}

	privateAddInvoiceData := *validAddInvoiceData
	privateAddInvoiceData.Private = true
	privateInvoice := &lnrpc.Invoice{
		Memo:            validAddInvoiceData.Memo,
		RPreimage:       validAddInvoiceData.Preimage[:],
		ValueMsat:       int64(validAddInvoiceData.Value),
		DescriptionHash: validAddInvoiceData.DescriptionHash,
		Expiry:          validAddInvoiceData.Expiry,
		CltvExpiry:      validAddInvoiceData.CltvExpiry,
		Private:         true,
	}
	privateAddInvoiceArgs := []addInvoiceArg{
		{in: privateInvoice},
	}

	fallbackAddrAddInvoiceData := *validAddInvoiceData
	fallbackAddrAddInvoiceData.FallbackAddr = fallbackAddr
	fallbackAddrInvoice := &lnrpc.Invoice{
		Memo:            validAddInvoiceData.Memo,
		RPreimage:       validAddInvoiceData.Preimage[:],
		ValueMsat:       int64(validAddInvoiceData.Value),
		DescriptionHash: validAddInvoiceData.DescriptionHash,
		Expiry:          validAddInvoiceData.Expiry,
		FallbackAddr:    fallbackAddrAddInvoiceData.FallbackAddr,
		CltvExpiry:      validAddInvoiceData.CltvExpiry,
	}
	fallbackAddrAddInvoiceArgs := []addInvoiceArg{
		{in: fallbackAddrInvoice},
	}

	ampAddInvoiceData := &invoicesrpc.AddInvoiceData{
		Memo:            validAddInvoiceData.Memo,
		Value:           validAddInvoiceData.Value,
		DescriptionHash: validAddInvoiceData.DescriptionHash,
		Expiry:          validAddInvoiceData.Expiry,
		CltvExpiry:      validAddInvoiceData.CltvExpiry,
		Amp:             true,
	}
	ampInvoice := &lnrpc.Invoice{
		Memo:            ampAddInvoiceData.Memo,
		ValueMsat:       int64(ampAddInvoiceData.Value),
		DescriptionHash: ampAddInvoiceData.DescriptionHash,
		Expiry:          ampAddInvoiceData.Expiry,
		CltvExpiry:      ampAddInvoiceData.CltvExpiry,
		IsAmp:           true,
	}
	ampAddInvoiceArgs := []addInvoiceArg{
		{in: ampInvoice},
	}

	hashAddInvoiceData := *validAddInvoiceData
	hashAddInvoiceData.Preimage = nil
	hashAddInvoiceData.Hash = &validRHash
	hashAddInvoiceData.HodlInvoice = true
	hashInvoice := &lnrpc.Invoice{
		Memo:            validAddInvoiceData.Memo,
		ValueMsat:       int64(validAddInvoiceData.Value),
		DescriptionHash: validAddInvoiceData.DescriptionHash,
		Expiry:          validAddInvoiceData.Expiry,
		CltvExpiry:      validAddInvoiceData.CltvExpiry,
	}
	hashAddInvoiceArgs := []addInvoiceArg{
		{in: hashInvoice},
	}

	blindedAddInvoiceData := *validAddInvoiceData
	blindedAddInvoiceData.BlindedPathCfg = &invoicesrpc.BlindedPathConfig{
		MinNumPathHops: 5,
	}
	numHops := uint32(blindedAddInvoiceData.BlindedPathCfg.MinNumPathHops)
	blindedInvoice := &lnrpc.Invoice{
		Memo:            validAddInvoiceData.Memo,
		RPreimage:       validAddInvoiceData.Preimage[:],
		ValueMsat:       int64(validAddInvoiceData.Value),
		DescriptionHash: validAddInvoiceData.DescriptionHash,
		Expiry:          validAddInvoiceData.Expiry,
		CltvExpiry:      validAddInvoiceData.CltvExpiry,
		IsBlinded:       true,
		BlindedPathConfig: &lnrpc.BlindedPathConfig{
			NumHops: &numHops,
		},
	}
	blindedAddInvoiceArgs := []addInvoiceArg{
		{in: blindedInvoice},
	}

	blindedZeroHopAddInvoiceData := *validAddInvoiceData
	blindedZeroHopAddInvoiceData.BlindedPathCfg = &invoicesrpc.BlindedPathConfig{}
	blindedZeroHopInvoice := &lnrpc.Invoice{
		Memo:            validAddInvoiceData.Memo,
		RPreimage:       validAddInvoiceData.Preimage[:],
		ValueMsat:       int64(validAddInvoiceData.Value),
		DescriptionHash: validAddInvoiceData.DescriptionHash,
		Expiry:          validAddInvoiceData.Expiry,
		CltvExpiry:      validAddInvoiceData.CltvExpiry,
		IsBlinded:       true,
	}
	blindedZeroHopAddInvoiceArgs := []addInvoiceArg{
		{in: blindedZeroHopInvoice},
	}

	routeHintAddInvoiceData := *validAddInvoiceData
	routeHintAddInvoiceData.RouteHints = validRouteHints
	routeHintInvoice := &lnrpc.Invoice{
		Memo:            validAddInvoiceData.Memo,
		RPreimage:       validAddInvoiceData.Preimage[:],
		ValueMsat:       int64(validAddInvoiceData.Value),
		DescriptionHash: validAddInvoiceData.DescriptionHash,
		Expiry:          validAddInvoiceData.Expiry,
		CltvExpiry:      validAddInvoiceData.CltvExpiry,
		RouteHints:      validRPCRouteHints,
	}
	routeHintAddInvoiceArgs := []addInvoiceArg{
		{in: routeHintInvoice},
	}

	errorAddInvoice := func(in *lnrpc.Invoice, opts ...grpc.CallOption) (
		*lnrpc.AddInvoiceResponse, error) {

		return nil, errors.New("error")
	}

	// Set up the test structure.
	type expect struct {
		addInvoiceArgs []addInvoiceArg
		hash           lntypes.Hash
		payRequest     string
		wantErr        bool
	}

	type testCase struct {
		name    string
		client  mockRPCClient
		invoice *invoicesrpc.AddInvoiceData
		expect  expect
	}

	// Run through the test cases.
	tests := []testCase{
		{
			name: "happy path",
			client: mockRPCClient{
				addInvoice: validAddInvoice,
			},
			invoice: validAddInvoiceData,
			expect: expect{
				addInvoiceArgs: validAddInvoiceArgs,
				hash:           validRHash,
				payRequest:     validPayReq,
			},
		},
		{
			name: "private invoice",
			client: mockRPCClient{
				addInvoice: validAddInvoice,
			},
			invoice: &privateAddInvoiceData,
			expect: expect{
				addInvoiceArgs: privateAddInvoiceArgs,
				hash:           validRHash,
				payRequest:     validPayReq,
			},
		},
		{
			name: "invoice with fallback address",
			client: mockRPCClient{
				addInvoice: validAddInvoice,
			},
			invoice: &fallbackAddrAddInvoiceData,
			expect: expect{
				addInvoiceArgs: fallbackAddrAddInvoiceArgs,
				hash:           validRHash,
				payRequest:     validPayReq,
			},
		},
		{
			name: "amp invoice",
			client: mockRPCClient{
				addInvoice: validAddInvoice,
			},
			invoice: ampAddInvoiceData,
			expect: expect{
				addInvoiceArgs: ampAddInvoiceArgs,
				hash:           validRHash,
				payRequest:     validPayReq,
			},
		},
		{
			name: "invoice with hash uses standard invoice path",
			client: mockRPCClient{
				addInvoice: validAddInvoice,
			},
			invoice: &hashAddInvoiceData,
			expect: expect{
				addInvoiceArgs: hashAddInvoiceArgs,
				hash:           validRHash,
				payRequest:     validPayReq,
			},
		},
		{
			name: "blinded invoice",
			client: mockRPCClient{
				addInvoice: validAddInvoice,
			},
			invoice: &blindedAddInvoiceData,
			expect: expect{
				addInvoiceArgs: blindedAddInvoiceArgs,
				hash:           validRHash,
				payRequest:     validPayReq,
			},
		},
		{
			name: "blinded invoice with zero min path hops",
			client: mockRPCClient{
				addInvoice: validAddInvoice,
			},
			invoice: &blindedZeroHopAddInvoiceData,
			expect: expect{
				addInvoiceArgs: blindedZeroHopAddInvoiceArgs,
				hash:           validRHash,
				payRequest:     validPayReq,
			},
		},
		{
			name: "invoice with route hints",
			client: mockRPCClient{
				addInvoice: validAddInvoice,
			},
			invoice: &routeHintAddInvoiceData,
			expect: expect{
				addInvoiceArgs: routeHintAddInvoiceArgs,
				hash:           validRHash,
				payRequest:     validPayReq,
			},
		},
		{
			name: "rpc client error",
			client: mockRPCClient{
				addInvoice: errorAddInvoice,
			},
			invoice: validAddInvoiceData,
			expect: expect{
				addInvoiceArgs: validAddInvoiceArgs,
				wantErr:        true,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ln := lightningClient{
				client: &test.client,
			}

			hash, payRequest, err := ln.AddInvoice(
				t.Context(), test.invoice,
			)

			// Check if an error (or no error) was received as
			// expected.
			if test.expect.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}

			// Check if the expected hash was returned.
			require.Equal(
				t, hash, test.expect.hash,
				"received unexpected hash",
			)

			// Check if the expected invoice was returned.
			require.Equal(
				t, payRequest, test.expect.payRequest,
				"received unexpected payment request",
			)

			// Check if the expected args were passed to the RPC
			// client call.
			assertAddInvoiceArgs(
				t, test.expect.addInvoiceArgs,
				test.client.addInvoiceArgs,
			)
		})
	}
}

// TestUnmarshalInvoice checks that invoices are decoded in every state that
// lnd reports, including pending settlement, and that unknown invoice states
// are rejected.
func TestUnmarshalInvoice(t *testing.T) {
	t.Parallel()

	const (
		accepted      = lnrpc.InvoiceHTLCState_ACCEPTED
		settled       = lnrpc.InvoiceHTLCState_SETTLED
		canceled      = lnrpc.InvoiceHTLCState_CANCELED
		pendingSettle = lnrpc.InvoiceHTLCState_PENDING_SETTLE
		failed        = lnrpc.InvoiceHTLCState_FAILED
	)

	var preimage lntypes.Preimage
	copy(preimage[:], "invoice preimage")
	hash := preimage.Hash()

	creationDate := time.Unix(1_700_000_000, 0)
	settleDate := time.Unix(1_700_000_600, 0)
	acceptTime := time.Unix(1_700_000_100, 0)
	resolveTime := time.Unix(1_700_000_200, 0)
	chanID := lnwire.NewShortChanIDFromInt(123)

	// rpcHtlc creates an rpc htlc with the given amount and state.
	rpcHtlc := func(amt uint64,
		state lnrpc.InvoiceHTLCState) *lnrpc.InvoiceHTLC {

		return &lnrpc.InvoiceHTLC{
			ChanId:      chanID.ToUint64(),
			AmtMsat:     amt,
			AcceptTime:  acceptTime.Unix(),
			ResolveTime: resolveTime.Unix(),
			State:       state,
		}
	}

	// htlc creates the htlc that rpcHtlc is expected to be decoded to.
	htlc := func(amt lnwire.MilliSatoshi,
		state lnrpc.InvoiceHTLCState) InvoiceHtlc {

		return InvoiceHtlc{
			ChannelID:   chanID,
			Amount:      amt,
			AcceptTime:  acceptTime,
			ResolveTime: resolveTime,
			State:       state,
		}
	}

	// rpcInvoice creates an rpc invoice that has its preimage set, as lnd
	// reports it for an ordinary invoice that it created itself. Like
	// lnd, it counts every htlc that did not fail as paid, including the
	// ones that are not final yet.
	rpcInvoice := func(state lnrpc.Invoice_InvoiceState, released bool,
		htlcs ...*lnrpc.InvoiceHTLC) *lnrpc.Invoice {

		var paid int64
		for _, h := range htlcs {
			if h.State != canceled && h.State != failed {
				paid += int64(h.AmtMsat)
			}
		}

		return &lnrpc.Invoice{
			Memo:             "memo",
			RPreimage:        preimage[:],
			RHash:            hash[:],
			ValueMsat:        3000,
			CreationDate:     creationDate.Unix(),
			SettleDate:       settleDate.Unix(),
			AmtPaidMsat:      paid,
			State:            state,
			Htlcs:            htlcs,
			AddIndex:         7,
			SettleIndex:      9,
			PreimageReleased: released,
		}
	}

	// invoice creates the invoice that rpcInvoice is expected to be
	// decoded to.
	invoice := func(state invpkg.ContractState, released bool,
		preimage *lntypes.Preimage, htlcs ...InvoiceHtlc) *Invoice {

		var paid lnwire.MilliSatoshi
		for _, h := range htlcs {
			if h.State != canceled && h.State != failed {
				paid += h.Amount
			}
		}

		return &Invoice{
			Preimage:         preimage,
			Hash:             hash,
			Memo:             "memo",
			Amount:           3000,
			AmountPaid:       paid,
			CreationDate:     creationDate,
			SettleDate:       settleDate,
			State:            state,
			PreimageReleased: released,
			Htlcs:            append([]InvoiceHtlc{}, htlcs...),
			AddIndex:         7,
			SettleIndex:      9,
		}
	}

	// AMP invoices do not have an invoice level preimage.
	ampResp := rpcInvoice(
		lnrpc.Invoice_SETTLED, false, rpcHtlc(3000, settled),
	)
	ampResp.RPreimage = nil
	ampResp.IsAmp = true

	invalidPreimageResp := rpcInvoice(lnrpc.Invoice_SETTLED, true)
	invalidPreimageResp.RPreimage = []byte{1, 2, 3}

	tests := []struct {
		name    string
		resp    *lnrpc.Invoice
		want    *Invoice
		wantErr string
	}{
		{
			name: "open",
			resp: rpcInvoice(lnrpc.Invoice_OPEN, false),
			want: invoice(invpkg.ContractOpen, false, nil),
		},
		{
			name: "accepted",
			resp: rpcInvoice(
				lnrpc.Invoice_ACCEPTED, false,
				rpcHtlc(1000, accepted),
				rpcHtlc(2000, accepted),
			),
			want: invoice(
				invpkg.ContractAccepted, false, nil,
				htlc(1000, accepted), htlc(2000, accepted),
			),
		},
		{
			name: "pending settle",
			resp: rpcInvoice(
				lnrpc.Invoice_PENDING_SETTLE, true,
				rpcHtlc(1000, settled),
				rpcHtlc(2000, pendingSettle),
			),
			want: invoice(
				invpkg.ContractPendingSettle, true, nil,
				htlc(1000, settled), htlc(2000, pendingSettle),
			),
		},
		{
			name: "settled",
			resp: rpcInvoice(
				lnrpc.Invoice_SETTLED, true,
				rpcHtlc(1000, settled), rpcHtlc(2000, settled),
			),
			want: invoice(
				invpkg.ContractSettled, true, &preimage,
				htlc(1000, settled), htlc(2000, settled),
			),
		},
		{
			name: "settled with pending duplicate htlc",
			resp: rpcInvoice(
				lnrpc.Invoice_SETTLED, true,
				rpcHtlc(3000, settled),
				rpcHtlc(3000, pendingSettle),
			),
			want: invoice(
				invpkg.ContractSettled, true, &preimage,
				htlc(3000, settled), htlc(3000, pendingSettle),
			),
		},
		{
			// lnd versions without pending settlement support do
			// not report preimage_released.
			name: "settled without preimage released",
			resp: rpcInvoice(
				lnrpc.Invoice_SETTLED, false,
				rpcHtlc(3000, settled),
			),
			want: invoice(
				invpkg.ContractSettled, false, &preimage,
				htlc(3000, settled),
			),
		},
		{
			name: "settled amp",
			resp: ampResp,
			want: invoice(
				invpkg.ContractSettled, false, nil,
				htlc(3000, settled),
			),
		},
		{
			name: "canceled before preimage release",
			resp: rpcInvoice(
				lnrpc.Invoice_CANCELED, false,
				rpcHtlc(3000, canceled),
			),
			want: invoice(
				invpkg.ContractCanceled, false, nil,
				htlc(3000, canceled),
			),
		},
		{
			name: "canceled after preimage release",
			resp: rpcInvoice(
				lnrpc.Invoice_CANCELED, true,
				rpcHtlc(1000, settled), rpcHtlc(2000, failed),
			),
			want: invoice(
				invpkg.ContractCanceled, true, nil,
				htlc(1000, settled), htlc(2000, failed),
			),
		},
		{
			name: "unknown htlc state is passed through",
			resp: rpcInvoice(
				lnrpc.Invoice_ACCEPTED, false,
				rpcHtlc(3000, 100),
			),
			want: invoice(
				invpkg.ContractAccepted, false, nil,
				htlc(3000, 100),
			),
		},
		{
			name:    "unknown invoice state",
			resp:    rpcInvoice(100, false),
			wantErr: "unknown invoice state: 100",
		},
		{
			name:    "settled with invalid preimage",
			resp:    invalidPreimageResp,
			wantErr: "invalid preimage length",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got, err := unmarshalInvoice(test.resp)
			if test.wantErr != "" {
				require.ErrorContains(t, err, test.wantErr)
				require.Nil(t, got)

				return
			}

			require.NoError(t, err)
			require.Equal(t, test.want, got)
		})
	}
}
