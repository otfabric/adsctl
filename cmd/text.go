// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// textStorage is how a PLC program stores a STRING whose declaration does not say it.
type textStorage int

const (
	notAsked textStorage = iota
	isLatin1
	isUTF8 // the project has the setting "UTF8 Encoding for STRING"
	isUnknown
)

// ask returns what the device says. One that does not know the request is older than
// the setting.
func (t *typeTable) ask(ctx context.Context) (textStorage, error) {
	if t.a.utf8 {
		return isUTF8, nil
	}
	b, err := t.d.Read(ctx, adscodec.GroupUploadInfo2, 0, adscodec.UploadInfoLen)
	switch {
	case lacks(err):
		return isLatin1, nil
	case errors.Is(err, adscodec.CodeInvalidAccess):
		return isUnknown, nil
	case err != nil:
		return notAsked, fmt.Errorf("how the device stores a STRING: %w", err)
	}
	info, err := adscodec.ParseUploadInfo(b)
	switch {
	case err != nil:
		return notAsked, errs.New(errs.Protocol, "invalid_answer", "how the device stores a STRING: %w", err)
	case info.Flags&adscodec.UploadFlagUTF8Strings != 0:
		return isUTF8, nil
	}
	return isLatin1, nil
}

// textInfo is what a device says about text. It is empty when the device says nothing.
type textInfo struct {
	Encoding string `json:"stringEncoding,omitempty"` // of a STRING whose declaration does not say it
	CodePage uint32 `json:"codePage,omitempty"`       // of names
}

func (a *app) textInfo(ctx context.Context, d *client.Device) textInfo {
	b, err := d.Read(ctx, adscodec.GroupUploadInfo2, 0, adscodec.UploadInfoLen)
	var info adscodec.UploadInfo
	if err == nil {
		info, err = adscodec.ParseUploadInfo(b)
	}
	if err != nil { // such as the system service, which has no symbols
		a.logger.Info("the device does not say how it stores text", "error", err)
		return textInfo{}
	}
	if info.Flags&adscodec.UploadFlagUTF8Strings != 0 {
		return textInfo{"UTF-8", uint32(info.CodePage)}
	}
	return textInfo{"Latin-1", uint32(info.CodePage)}
}

// with returns the type table for the values of the program. It is nil when nothing
// needs one: then the elementary types and Latin-1 hold.
func (p textStorage) with(types *adscodec.Types) *adscodec.Types {
	switch p {
	case isUTF8:
		return types.WithUTF8Strings()
	case isUnknown:
		return types.WithUnknownStrings()
	}
	return types
}

// needsText tells whether the bytes of a value depend on how the program stores a STRING.
// go-ads decides it: convert fails with a table that does not know that, and only then.
func needsText(types *adscodec.Types, convert func(*adscodec.Types) error) bool {
	return errors.Is(convert(types.WithUnknownStrings()), adscodec.ErrUnsupportedType) && !errors.Is(convert(types), adscodec.ErrUnsupportedType)
}

// toWrite returns the table to convert a value with. It asks the device only when the
// bytes depend on the answer.
func (t *typeTable) toWrite(ctx context.Context, convert func(*adscodec.Types) error) (*adscodec.Types, error) {
	if t.text == notAsked {
		if !needsText(t.codec, convert) {
			return t.codec, nil
		}
		var err error
		if t.text, err = t.ask(ctx); err != nil {
			return nil, err
		}
	}
	return t.text.with(t.codec), nil
}

// toShow returns the table to decode the bytes of a symbol with. It asks the device only
// when a text in them depends on the answer. A device that cannot tell is no error: such
// text is shown as bytes then. An answer that the program changed is one, as is a
// connection that no longer works: nobody knows then what the bytes mean.
func (t *typeTable) toShow(ctx context.Context, s adscodec.Symbol, b []byte) (*adscodec.Types, error) {
	return t.toShowText(ctx, b, func(types *adscodec.Types) error { _, err := types.DecodeSymbol(s, b); return err })
}

// toShowText is toShow for bytes that decode converts.
func (t *typeTable) toShowText(ctx context.Context, b []byte, decode func(*adscodec.Types) error) (*adscodec.Types, error) {
	if t.text == notAsked {
		high := slices.ContainsFunc(b, func(c byte) bool { return c >= utf8.RuneSelf })
		if !high || !needsText(t.codec, decode) {
			return t.codec, nil
		}
		text, err := t.ask(ctx)
		if err != nil {
			switch errs.Classify(err).Kind {
			case errs.Transport, errs.Timeout, errs.Interrupted:
				return nil, err
			}
			if programChanged(err) {
				return nil, err
			}
			t.noText(err)
			text = isUnknown
		}
		t.text = text
	}
	return t.text.with(t.codec), nil
}

func (t *typeTable) noText(err error) {
	t.a.warn("text that is not ASCII is shown as bytes: %s", output.Safe(errs.Classify(err).Message))
}

// encodePlace converts the text of a value for a place, which has only a type.
func (t *typeTable) encodePlace(ctx context.Context, typ, text string) ([]byte, error) {
	types, err := t.toWrite(ctx, func(types *adscodec.Types) error { _, err := encodeText(types, typ, text); return err })
	if err != nil {
		return nil, err
	}
	return encodeText(types, typ, text)
}

// checkPlace finds a mistake in the text of a value before there is a connection. How
// a text that is not ASCII is stored, only the device tells.
func checkPlace(typ, text string) error {
	if needsText(nil, func(types *adscodec.Types) error { _, err := encodeText(types, typ, text); return err }) {
		return nil
	}
	_, err := encodeText(nil, typ, text)
	return err
}

// atPlace is the symbol for an index group and offset.
func atPlace(group, offset uint32, typ string) adscodec.Symbol {
	return adscodec.Symbol{Name: fmt.Sprintf("%#x:%#x", group, offset), Group: group, Offset: offset, Type: typ}
}
