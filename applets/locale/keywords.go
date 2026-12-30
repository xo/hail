package locale

// category is a category of the locale. A keyword is its name, "=" and its
// value, with the quotes that -k writes.
type category struct {
	name     string
	keywords []string
}

// The names of the days and the months, which two keywords have.
const (
	months      = `"January;February;March;April;May;June;July;August;September;October;November;December"`
	shortMonths = `"Jan;Feb;Mar;Apr;May;Jun;Jul;Aug;Sep;Oct;Nov;Dec"`
)

// categories holds the categories, in the order of locale. The values are those
// that POSIX gives to the locale POSIX, and those of the locale C of glibc for
// the categories and the keywords that POSIX does not have.
var categories = []category{
	{"LC_CTYPE", []string{
		`ctype-class-names="upper";"lower";"alpha";"digit";"xdigit";"space";"print";"graph";"blank";"cntrl";"punct";"alnum"`,
		`ctype-map-names="toupper";"tolower"`,
		`ctype-mb-cur-max=@max`,
		`charmap="@"`,
	}},
	{"LC_NUMERIC", []string{
		`decimal_point="."`, `thousands_sep=""`, `grouping=-1`,
		`numeric-decimal-point-wc=46`, `numeric-thousands-sep-wc=0`, `numeric-codeset="@"`,
	}},
	{"LC_TIME", []string{
		`abday="Sun;Mon;Tue;Wed;Thu;Fri;Sat"`,
		`day="Sunday;Monday;Tuesday;Wednesday;Thursday;Friday;Saturday"`,
		`abmon=` + shortMonths,
		`mon=` + months,
		`am_pm="AM;PM"`,
		`d_t_fmt="%a %b %e %H:%M:%S %Y"`, `d_fmt="%m/%d/%y"`, `t_fmt="%H:%M:%S"`, `t_fmt_ampm="%I:%M:%S %p"`,
		`era=`, `era_year=""`, `era_d_fmt=""`, `alt_digits=`, `era_d_t_fmt=""`, `era_t_fmt=""`,
		`week-ndays=7`, `week-1stday=19971130`, `week-1stweek=4`, `first_weekday=1`, `first_workday=2`,
		`cal_direction=1`, `timezone=""`, `date_fmt="%a %b %e %H:%M:%S %Z %Y"`, `time-codeset="@"`,
		`alt_mon=` + months,
		`ab_alt_mon=` + shortMonths,
	}},
	{"LC_COLLATE", []string{`collate-nrules=0`, `collate-rulesets=""`, `collate-codeset="@"`}},
	{"LC_MONETARY", []string{
		`int_curr_symbol=""`, `currency_symbol=""`, `mon_decimal_point=""`, `mon_thousands_sep=""`, `mon_grouping=-1`,
		`positive_sign=""`, `negative_sign=""`, `int_frac_digits=-1`, `frac_digits=-1`,
		`p_cs_precedes=-1`, `p_sep_by_space=-1`, `n_cs_precedes=-1`, `n_sep_by_space=-1`, `p_sign_posn=-1`, `n_sign_posn=-1`,
		`crncystr="-"`,
		`int_p_cs_precedes=-1`, `int_p_sep_by_space=-1`, `int_n_cs_precedes=-1`, `int_n_sep_by_space=-1`,
		`int_p_sign_posn=-1`, `int_n_sign_posn=-1`, `monetary-codeset="@"`,
	}},
	{"LC_MESSAGES", []string{`yesexpr="^[yY]"`, `noexpr="^[nN]"`, `yesstr=""`, `nostr=""`, `messages-codeset="@"`}},
	{"LC_PAPER", []string{`height=297`, `width=210`, `paper-codeset="@"`}},
	{"LC_NAME", []string{
		`name_fmt="%p%t%g%t%m%t%f"`, `name_gen=""`, `name_mr=""`, `name_mrs=""`, `name_miss=""`, `name_ms=""`, `name-codeset="@"`,
	}},
	{"LC_ADDRESS", []string{
		`postal_fmt="%a%N%f%N%d%N%b%N%s %h %e %r%N%C-%z %T%N%c%N"`,
		`country_name=""`, `country_post=""`, `country_ab2=""`, `country_ab3=""`, `country_car=""`, `country_num=0`, `country_isbn=""`,
		`lang_name=""`, `lang_ab=""`, `lang_term=""`, `lang_lib=""`, `address-codeset="@"`,
	}},
	{"LC_TELEPHONE", []string{`tel_int_fmt="+%c %a %l"`, `tel_dom_fmt=""`, `int_select=""`, `int_prefix=""`, `telephone-codeset="@"`}},
	{"LC_MEASUREMENT", []string{`measurement=1`, `measurement-codeset="@"`}},
	{"LC_IDENTIFICATION", []string{`title="C locale"`, `identification-codeset="@"`}},
}
