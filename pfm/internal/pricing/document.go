package pricing

import (
	"encoding/json"
	"fmt"
	"io"
)

// RefreshReport is what the refresh that served a table did, as the document
// states it: Changed and Persisted only for a refreshed table. Reason is never
// written now; it stays so a document an older pfm saved while a pfm update
// ran still decodes.
type RefreshReport struct {
	Status       string `json:"status"`
	Reason       string `json:"reason,omitempty"`
	Error        string `json:"error,omitempty"`
	Changed      *bool  `json:"changed,omitempty"`
	Persisted    *bool  `json:"persisted,omitempty"`
	PersistError string `json:"persist_error,omitempty"`
	StampError   string `json:"stamp_error,omitempty"`
	// Carried lists the models whose rows the refresh kept from the previous table
	// because the fetched pages priced them in a way that would not fold.
	Carried []string `json:"carried,omitempty"`
}

// Document is the `pfm model-cost --json` document: the served table, where
// it came from, the refresh that served it and the override merged into it.
// A saved one is a reproducible price table for `pfm tokens --prices`.
type Document struct {
	Version    int           `json:"version"`
	FetchedAt  string        `json:"fetched_at"`
	CheckedAt  string        `json:"checked_at,omitempty"`
	Sources    []Source      `json:"sources"`
	ServedFrom string        `json:"served_from"`
	File       string        `json:"file,omitempty"`
	FileError  string        `json:"file_error,omitempty"`
	Refresh    RefreshReport `json:"refresh"`
	Override   *Override     `json:"override"`
	Billing    *Billing      `json:"billing,omitempty"`
	Model      string        `json:"model,omitempty"`
	Rows       []Row         `json:"rows"`
}

// EncodeDocument writes doc as pfm model-cost --json prints it: two-space
// indented, newline-terminated, no HTML escaping.
func EncodeDocument(w io.Writer, doc Document) error {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(doc); err != nil {
		return fmt.Errorf("encode price document: %w", err)
	}
	return nil
}

// DecodeDocument reads and validates one saved document; name labels every
// error. Its rows are served rows: each carries the source pfm set.
func DecodeDocument(content []byte, name string) (Document, error) {
	var doc Document
	if err := strictUnmarshal(content, &doc); err != nil {
		return Document{}, fmt.Errorf("price document %s: %w", name, err)
	}
	version := doc.Version
	if err := checkVersion(&version); err != nil {
		return Document{}, fmt.Errorf("price document %s: %w", name, err)
	}
	rows := make([]Row, len(doc.Rows))
	for i, row := range doc.Rows {
		// A saved row's source only labels where pfm served it from; the book
		// is priced by the rates, so whatever the label says never refuses the
		// document. The copy the table check reads carries none, as a table's
		// rows do.
		row.Source = ""
		rows[i] = row
	}
	if err := validate(
		Table{Version: doc.Version, FetchedAt: doc.FetchedAt, Sources: doc.Sources, Rows: rows},
	); err != nil {
		return Document{}, fmt.Errorf("price document %s: %w", name, err)
	}
	if doc.Billing != nil {
		multiplier, err := billingMultiplier(doc.Billing.Route, doc.Billing.Region)
		if err != nil {
			return Document{}, fmt.Errorf("price document %s: %w", name, err)
		}
		if multiplier != doc.Billing.Multiplier || (!doc.Billing.Configured && *doc.Billing != defaultBilling()) {
			return Document{}, fmt.Errorf(
				"price document %s: billing multiplier or configured flag contradicts route/region",
				name,
			)
		}
	}
	if doc.Override != nil && (doc.Override.Path == "" || doc.Override.Rows < 0) {
		return Document{}, fmt.Errorf("price document %s: override needs a path and a row count", name)
	}
	return doc, nil
}

// Table is the document's rows as a price table, sources kept.
func (doc Document) Table() Table {
	return Table{Version: doc.Version, FetchedAt: doc.FetchedAt, Sources: doc.Sources, Rows: doc.Rows}
}
