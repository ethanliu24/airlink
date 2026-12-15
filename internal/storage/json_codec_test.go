package storage

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestJSONCodecRoundTrip(t *testing.T) {
	type settings struct {
		DisplayName string `json:"displayName"`
	}
	codec := JSONCodec[settings]{Version: 2}
	want := settings{DisplayName: "Airlink"}
	var encoded bytes.Buffer

	require.NoError(t, codec.Encode(&encoded, &want))
	require.JSONEq(t, `{"version":2,"data":{"displayName":"Airlink"}}`, encoded.String())
	encoded.WriteString(" \n\t")

	got, err := codec.Decode(&encoded)
	require.NoError(t, err)
	require.Equal(t, &want, got)
}

func TestJSONCodecRoundTripsNilSlice(t *testing.T) {
	codec := JSONCodec[[]string]{Version: 1}
	var items []string
	var encoded bytes.Buffer

	require.NoError(t, codec.Encode(&encoded, &items))
	require.JSONEq(t, `{"version":1,"data":null}`, encoded.String())
	got, err := codec.Decode(&encoded)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Nil(t, *got)
}

func TestJSONCodecRejectsInvalidDocuments(t *testing.T) {
	codec := JSONCodec[int]{Version: 2}
	for _, tt := range []struct {
		name    string
		input   string
		wantErr string
	}{
		{name: "empty input", input: "", wantErr: "decode JSON document"},
		{name: "malformed document", input: `{"version":2,`, wantErr: "decode JSON document"},
		{name: "missing version", input: `{"data":1}`, wantErr: "unsupported JSON document version 0, expected 2"},
		{name: "null version", input: `{"version":null,"data":1}`, wantErr: "unsupported JSON document version 0, expected 2"},
		{name: "negative version", input: `{"version":-1,"data":1}`, wantErr: "unsupported JSON document version -1, expected 2"},
		{name: "older version", input: `{"version":1,"data":"different schema"}`, wantErr: "unsupported JSON document version 1"},
		{name: "newer version", input: `{"version":3,"data":1}`, wantErr: "unsupported JSON document version 3"},
		{name: "missing data", input: `{"version":2}`, wantErr: "no data field"},
		{name: "invalid payload type", input: `{"version":2,"data":"one"}`, wantErr: "decode JSON document data"},
		{name: "second JSON value", input: `{"version":2,"data":1} 2`, wantErr: "unexpected content after JSON document"},
		{name: "trailing garbage", input: `{"version":2,"data":1} x`, wantErr: "read after JSON document"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := codec.Decode(strings.NewReader(tt.input))
			require.ErrorContains(t, err, tt.wantErr)
			require.Nil(t, got)
		})
	}
}

func TestJSONCodecRejectsInvalidConfigurationAndInput(t *testing.T) {
	var encoded bytes.Buffer
	unversioned := JSONCodec[int]{}
	data := 1
	require.ErrorContains(t, unversioned.Encode(&encoded, &data), "invalid JSON codec version")
	got, err := unversioned.Decode(strings.NewReader(`{"version":1,"data":1}`))
	require.ErrorContains(t, err, "invalid JSON codec version")
	require.Nil(t, got)

	codec := JSONCodec[int]{Version: 1}
	require.ErrorContains(t, codec.Encode(&encoded, nil), "nil value")

	unsupported := JSONCodec[chan int]{Version: 1}
	channel := make(chan int)
	require.ErrorContains(t, unsupported.Encode(&encoded, &channel), "unsupported type")
	require.Empty(t, encoded.String())
}

func TestJSONCodecReportsFailedWrites(t *testing.T) {
	codec := JSONCodec[int]{Version: 1}
	value := 42
	writeErr := errors.New("disk write failed")
	require.ErrorIs(t, codec.Encode(jsonTestWriter(func([]byte) (int, error) {
		return 1, writeErr
	}), &value), writeErr)
	require.ErrorIs(t, codec.Encode(jsonTestWriter(func(p []byte) (int, error) {
		return len(p) - 1, nil
	}), &value), io.ErrShortWrite)
}

type jsonTestWriter func([]byte) (int, error)

func (w jsonTestWriter) Write(p []byte) (int, error) {
	return w(p)
}
