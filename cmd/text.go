// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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

// toWrite returns the table to convert text for a value with. It asks the device only when
// the text is not ASCII, or can have such a character as an escape in JSON.
func (t *typeTable) toWrite(ctx context.Context, text string) (*adscodec.Types, error) {
	if ascii(text) && !strings.Contains(text, `\u`) {
		return t.codec, nil
	}
	if t.text == notAsked {
		var err error
		if t.text, err = t.ask(ctx); err != nil {
			return nil, err
		}
	}
	return t.text.with(t.codec), nil
}

// toShow returns the table to decode the bytes of a symbol with. It asks the device only
// when a text in them can depend on the answer. Without an answer, text that is not ASCII
// is shown as bytes.
func (t *typeTable) toShow(ctx context.Context, s adscodec.Symbol, b []byte) *adscodec.Types {
	if !slices.ContainsFunc(b, func(c byte) bool { return c >= utf8.RuneSelf }) || elementary(s.Type) && !isString(s.Type) {
		return t.codec
	}
	if t.text == notAsked {
		var err error
		if t.text, err = t.ask(ctx); err != nil {
			t.a.warn("text that is not ASCII is shown as bytes: %s", output.Safe(errs.Classify(err).Message))
			t.text = isUnknown
		}
	}
	return t.text.with(t.codec)
}

// isString tells whether typ is a STRING, and not a WSTRING.
func isString(typ string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(typ)), "STRING")
}

// encodePlace converts the text of a value for a place, which has only a type.
func (t *typeTable) encodePlace(ctx context.Context, typ, text string) ([]byte, error) {
	if !isString(typ) {
		return encodeText(nil, typ, text)
	}
	types, err := t.toWrite(ctx, text)
	if err != nil {
		return nil, err
	}
	return encodeText(types, typ, text)
}

// checkPlace finds a mistake in the text of a value before there is a connection. How
// a text that is not ASCII is stored, only the device tells.
func checkPlace(typ, text string) error {
	if isString(typ) && elementary(typ) && !ascii(text) {
		return nil
	}
	_, err := encodeText(nil, typ, text)
	return err
}

// place returns the value at an index group and offset.
func (t *typeTable) place(ctx context.Context, group, offset uint32, typ string, b []byte) located {
	s := adscodec.Symbol{Name: fmt.Sprintf("%#x:%#x", group, offset), Type: typ}
	var types *adscodec.Types
	if isString(typ) {
		types = t.toShow(ctx, s, b)
	}
	return located{group, offset, newValue(types, s, b)}
}
