package httpapi

import "testing"

func TestParseFormSubmissionNaturalFreeText(t *testing.T) {
	fc := ServiceFormConfig{
		RequiredFields: []ServiceFormField{
			{Key: "detail", Label: "Detail Kebutuhan", Aliases: []string{"detail", "deskripsi", "kebutuhan", "file", "judul"}, Required: true},
			{Key: "deadline", Label: "Deadline", Aliases: []string{"deadline", "tenggat"}, Required: true},
		},
	}

	// Exact messages from the stuck AI Lab session.
	cases := []struct {
		name         string
		msg          string
		wantDetail   string
		wantDeadline string
		wantMissing  int
	}{
		{
			name:         "uas_deadline_besok_exact",
			msg:          "untuk tugas uas deadline besok",
			wantDetail:   "untuk tugas uas",
			wantDeadline: "besok",
			wantMissing:  0,
		},
		{
			name:         "uas_kak_deadline_nya_besok_kak",
			msg:          "untuk tugas uas kak , deadline nya besok kak",
			wantDetail:   "untuk tugas uas",
			wantDeadline: "besok",
			wantMissing:  0,
		},
		{
			name:         "only_deadline_natural",
			msg:          "deadline nya besok kak",
			wantDetail:   "",
			wantDeadline: "besok",
			wantMissing:  1,
		},
		{
			name:         "only_detail_natural",
			msg:          "untuk tugas makalah ai 10 halaman",
			wantDetail:   "untuk tugas makalah ai 10 halaman",
			wantDeadline: "",
			wantMissing:  1,
		},
		{
			name:         "greeting_ignored",
			msg:          "halo kak",
			wantDetail:   "",
			wantDeadline: "",
			wantMissing:  2,
		},
		{
			name:         "question_ignored",
			msg:          "deadline paling cepat kapan kak?",
			wantDetail:   "",
			wantDeadline: "",
			wantMissing:  2,
		},
		{
			name:         "short_ack_ignored",
			msg:          "oke siap kak",
			wantDetail:   "",
			wantDeadline: "",
			wantMissing:  2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			merged, _ := parseFormSubmission(tc.msg, nil, fc, false, "")
			missing := validateRequiredFields(merged, fc)
			if len(missing) != tc.wantMissing {
				t.Fatalf("msg=%q: missing=%v (want len %d), merged=%v", tc.msg, missing, tc.wantMissing, merged)
			}
			if tc.wantDeadline != "" && merged["deadline"] != tc.wantDeadline {
				t.Fatalf("msg=%q: deadline=%q, want %q", tc.msg, merged["deadline"], tc.wantDeadline)
			}
			if tc.wantDetail != "" && merged["detail"] != tc.wantDetail {
				t.Fatalf("msg=%q: detail=%q, want %q", tc.msg, merged["detail"], tc.wantDetail)
			}
		})
	}
}
