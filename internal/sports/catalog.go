package sports

// CatalogItem is a well-known league the UI offers to add. Any other ESPN
// slug or TheSportsDB id can be added by hand.
type CatalogItem struct {
	Source       Source `json:"source"`
	SourceKey    string `json:"source_key"`
	Name         string `json:"name"`
	Abbreviation string `json:"abbreviation"`
	Sport        string `json:"sport"`
	Kind         Kind   `json:"kind"`
}

// Catalog lists well-known leagues. ESPN has no F2 schedule, so F2 comes
// from TheSportsDB.
var Catalog = []CatalogItem{
	{SourceESPN, "football/nfl", "NFL", "NFL", "American Football", KindTeam},
	{SourceESPN, "football/college-football", "College Football", "NCAAF", "American Football", KindTeam},
	{SourceESPN, "basketball/nba", "NBA", "NBA", "Basketball", KindTeam},
	{SourceESPN, "basketball/wnba", "WNBA", "WNBA", "Basketball", KindTeam},
	{SourceESPN, "basketball/mens-college-basketball", "Men's College Basketball", "NCAAM", "Basketball", KindTeam},
	{SourceESPN, "basketball/womens-college-basketball", "Women's College Basketball", "NCAAW", "Basketball", KindTeam},
	{SourceESPN, "hockey/nhl", "NHL", "NHL", "Ice Hockey", KindTeam},
	{SourceESPN, "baseball/mlb", "MLB", "MLB", "Baseball", KindTeam},
	{SourceESPN, "soccer/eng.1", "Premier League", "EPL", "Soccer", KindTeam},
	{SourceESPN, "soccer/esp.1", "LaLiga", "LALIGA", "Soccer", KindTeam},
	{SourceESPN, "soccer/ger.1", "Bundesliga", "BUN", "Soccer", KindTeam},
	{SourceESPN, "soccer/ita.1", "Serie A", "SA", "Soccer", KindTeam},
	{SourceESPN, "soccer/fra.1", "Ligue 1", "L1", "Soccer", KindTeam},
	{SourceESPN, "soccer/usa.1", "MLS", "MLS", "Soccer", KindTeam},
	{SourceESPN, "soccer/uefa.champions", "UEFA Champions League", "UCL", "Soccer", KindTeam},
	{SourceESPN, "soccer/uefa.europa", "UEFA Europa League", "UEL", "Soccer", KindTeam},
	{SourceESPN, "racing/f1", "Formula 1", "F1", "Motorsport", KindMotorsport},
	{SourceESPN, "racing/irl", "IndyCar", "INDY", "Motorsport", KindMotorsport},
	{SourceESPN, "racing/nascar-premier", "NASCAR Cup Series", "NASCAR", "Motorsport", KindMotorsport},
	{SourceESPN, "golf/pga", "PGA Tour", "PGA", "Golf", KindOther},
	{SourceESPN, "mma/ufc", "UFC", "UFC", "MMA", KindOther},
	{SourceTheSportsDB, "4370", "Formula 1", "F1", "Motorsport", KindMotorsport},
	{SourceTheSportsDB, "4486", "Formula 2", "F2", "Motorsport", KindMotorsport},
	{SourceTheSportsDB, "4407", "MotoGP", "MotoGP", "Motorsport", KindMotorsport},
	{SourceTheSportsDB, "4328", "English Premier League", "EPL", "Soccer", KindTeam},
	{SourceTheSportsDB, "4387", "NBA", "NBA", "Basketball", KindTeam},
	{SourceTheSportsDB, "4391", "NFL", "NFL", "American Football", KindTeam},
	{SourceTheSportsDB, "4380", "NHL", "NHL", "Ice Hockey", KindTeam},
	{SourceTheSportsDB, "4424", "MLB", "MLB", "Baseball", KindTeam},
}

// CatalogEntry looks up a league in the catalog.
func CatalogEntry(src Source, key string) (CatalogItem, bool) {
	for _, c := range Catalog {
		if c.Source == src && c.SourceKey == key {
			return c, true
		}
	}
	return CatalogItem{}, false
}
