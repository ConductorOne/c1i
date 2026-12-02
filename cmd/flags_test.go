package cmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestMarkRequiredAnnotatesUsage(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().String("foo", "", "Foo flag")
	cmd.Flags().String("bar", "", "Bar flag")

	markRequired(cmd, "foo", "bar")

	for _, n := range []string{"foo", "bar"} {
		f := cmd.Flags().Lookup(n)
		if f == nil {
			t.Fatalf("flag %s missing", n)
		}
		if !strings.Contains(f.Usage, "(required)") {
			t.Errorf("flag --%s usage should contain (required), got %q", n, f.Usage)
		}
	}
}

func TestMarkRequiredIdempotent(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().String("foo", "", "Foo flag")

	markRequired(cmd, "foo")
	markRequired(cmd, "foo")

	got := cmd.Flags().Lookup("foo").Usage
	if strings.Count(got, "(required)") != 1 {
		t.Errorf("expected single (required) marker, got %q", got)
	}
}

func TestLimitReached(t *testing.T) {
	cases := []struct {
		emitted int
		limit   int
		want    bool
	}{
		{0, 0, false},   // unlimited, no rows yet
		{100, 0, false}, // unlimited, plenty of rows
		{4, 5, false},   // under cap
		{5, 5, true},    // at cap
		{6, 5, true},    // over cap (defensive)
		{10, -1, false}, // negative limit treated as unlimited
		{0, 1, false},   // limit set, no rows yet
		{1, 1, true},    // single-item limit hit on first emit
	}
	for _, tc := range cases {
		if got := limitReached(tc.emitted, tc.limit); got != tc.want {
			t.Errorf("limitReached(emitted=%d, limit=%d) = %v, want %v",
				tc.emitted, tc.limit, got, tc.want)
		}
	}
}

func TestEffectivePageSize(t *testing.T) {
	cases := []struct {
		name      string
		requested int
		limit     int
		emitted   int
		want      int
	}{
		{"unlimited returns requested as-is", 50, 0, 0, 50},
		{"limit unset (negative) returns requested", 50, -5, 10, 50},
		{"limit larger than requested returns requested", 50, 200, 0, 50},
		{"limit equal to requested on first page returns requested", 50, 50, 0, 50},
		{"limit smaller than requested tightens", 50, 3, 0, 3},
		{"limit smaller across pages tightens to remaining", 50, 75, 50, 25},
		{"emitted at limit returns 1 (defensive — outer loop should stop first)", 50, 5, 5, 1},
		{"emitted past limit returns 1 (defensive)", 50, 5, 7, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := effectivePageSize(tc.requested, tc.limit, tc.emitted)
			if got != tc.want {
				t.Errorf("effectivePageSize(req=%d, lim=%d, em=%d) = %d, want %d",
					tc.requested, tc.limit, tc.emitted, got, tc.want)
			}
		})
	}
}

func TestRequireNonEmpty(t *testing.T) {
	mkCmd := func() *cobra.Command {
		cmd := &cobra.Command{Use: "test"}
		cmd.Flags().String("a", "", "")
		cmd.Flags().String("b", "", "")
		cmd.Flags().String("c", "", "")
		return cmd
	}

	t.Run("all set", func(t *testing.T) {
		cmd := mkCmd()
		_ = cmd.Flags().Set("a", "x")
		_ = cmd.Flags().Set("b", "y")
		if err := requireNonEmpty(cmd, "a", "b"); err != nil {
			t.Fatalf("expected nil, got %v", err)
		}
	})

	t.Run("single missing", func(t *testing.T) {
		cmd := mkCmd()
		_ = cmd.Flags().Set("a", "x")
		err := requireNonEmpty(cmd, "a", "b")
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.Contains(err.Error(), `"b"`) {
			t.Errorf("expected error to mention b, got %v", err)
		}
	})

	t.Run("multiple missing", func(t *testing.T) {
		cmd := mkCmd()
		err := requireNonEmpty(cmd, "a", "b", "c")
		if err == nil {
			t.Fatal("expected error")
		}
		for _, want := range []string{`"a"`, `"b"`, `"c"`} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("expected error to mention %s, got %v", want, err)
			}
		}
	})

	t.Run("unset flag reads as required, not as empty", func(t *testing.T) {
		cmd := mkCmd()
		_ = cmd.Flags().Set("a", "x")
		err := requireNonEmpty(cmd, "a", "b")
		if err == nil || err.Error() != `required flag(s) "b" not set` {
			t.Errorf("err = %v, want required flag(s) \"b\" not set", err)
		}
	})

	t.Run("several unset flags use cobra's list form", func(t *testing.T) {
		err := requireNonEmpty(mkCmd(), "a", "b")
		if err == nil || err.Error() != `required flag(s) "a", "b" not set` {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("given but blank keeps the non-empty wording", func(t *testing.T) {
		cmd := mkCmd()
		_ = cmd.Flags().Set("a", "  ")
		err := requireNonEmpty(cmd, "a")
		if err == nil || err.Error() != "flag --a requires a non-empty value" {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("unset and blank together report both", func(t *testing.T) {
		cmd := mkCmd()
		_ = cmd.Flags().Set("a", "")
		err := requireNonEmpty(cmd, "a", "b")
		want := `required flag(s) "b" not set; flag --a requires a non-empty value`
		if err == nil || err.Error() != want {
			t.Errorf("err = %v, want %s", err, want)
		}
	})

	// An empty required value is a usage problem: the error must classify as a
	// *usageError (exit 2) at every call site, not just the ones that used to
	// wrap it inline.
	t.Run("returns usageError (exit 2)", func(t *testing.T) {
		cmd := mkCmd()
		err := requireNonEmpty(cmd, "a")
		var ue *usageError
		if !errors.As(err, &ue) {
			t.Errorf("error %v is not a *usageError", err)
		}
	})
}

// Rows with no id carry no evidence of a repeat, so pages of them must never
// count toward a stuck cursor on a command whose rows have none.
func TestPaginationCursorGuardIgnoresEmptyIDs(t *testing.T) {
	g := newPaginationCursorGuard()
	for i := 0; i < 5; i++ {
		if err := g.checkIDlessPage(nil, "GET /x", 2); err != nil {
			t.Fatalf("page %d of id-less rows: %v", i, err)
		}
	}
}

// A row with no id on an otherwise-seen page might be new, so it is emitted;
// the seen row beside it is not. A page with any new id is emitted whole,
// repeats included, since an id need not be unique.
func TestPaginationCursorGuardKeepsPageWithIDlessRow(t *testing.T) {
	g := newPaginationCursorGuard()
	_, _ = g.checkPage(nil, "GET /x", []string{"a", "b"})
	keep, err := g.checkPage(nil, "GET /x", []string{"", "a"})
	if err != nil || !keep[0] || keep[1] {
		t.Fatalf("stale page: keep=%v err=%v, want [true false]", keep, err)
	}
	keep, err = g.checkPage(nil, "GET /x", []string{"", "a", "c", "c"})
	if err != nil || !keep[0] || !keep[1] || !keep[2] || !keep[3] {
		t.Fatalf("fresh page: keep=%v err=%v, want all true", keep, err)
	}
}

// TestValidateBlankFlagsRejectsWhitespace pins that a whitespace-only value
// is refused like "", while an unset flag and a real value pass through.
func TestValidateBlankFlagsRejectsWhitespace(t *testing.T) {
	for _, tc := range []struct {
		set     bool
		val     string
		wantErr bool
	}{{false, "", false}, {true, "x", false}, {true, " x ", false}, {true, "", true}, {true, "  \t\n", true},
		// Invisible-only values: zero-width space, BOM, NBSP, and a mix.
		{true, "\u200b", true}, {true, "\ufeff", true}, {true, "\u00a0", true}, {true, " \u200b\ufeff\u00a0 ", true},
		{true, "\u200bx", false}, {true, "é", false},
		// Legitimate names carrying invisible runes must still pass:
		// decomposed "é", an emoji ZWJ sequence, RTL text with an RLM.
		{true, "e\u0301", false}, {true, "\U0001F468\u200D\U0001F469\u200D\U0001F467", false}, {true, "\u200Fשלום", false}} {
		cmd := &cobra.Command{Use: "test"}
		cmd.Flags().String("a", "", "")
		if tc.set {
			_ = cmd.Flags().Set("a", tc.val)
		}
		err := validateBlankFlags(cmd)
		var ue *usageError
		if tc.wantErr != errors.As(err, &ue) {
			t.Errorf("set=%v %q: err = %v, wantErr %v", tc.set, tc.val, err, tc.wantErr)
		}
	}
}

func TestFlagOn(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	cmd.Flags().Bool("b", false, "")
	cmd.Flags().String("s", "", "")

	if flagOn(cmd, "missing") {
		t.Error("missing flag should be off")
	}
	if flagOn(cmd, "b") {
		t.Error("unset bool should be off")
	}
	if err := cmd.Flags().Set("b", "false"); err != nil {
		t.Fatal(err)
	}
	if flagOn(cmd, "b") {
		t.Error("explicit false bool should be off")
	}
	if err := cmd.Flags().Set("b", "true"); err != nil {
		t.Fatal(err)
	}
	if !flagOn(cmd, "b") {
		t.Error("true bool should be on")
	}
	if err := cmd.Flags().Set("s", "x"); err != nil {
		t.Fatal(err)
	}
	if !flagOn(cmd, "s") {
		t.Error("given string flag should be on")
	}
}
