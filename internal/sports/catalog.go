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
	{SourceESPN, "soccer/eng.league_cup", "Carabao Cup", "EFL CUP", "Soccer", KindTeam},
	{SourceESPN, "soccer/eng.fa", "FA Cup", "FA CUP", "Soccer", KindTeam},
	{SourceESPN, "soccer/eng.2", "EFL Championship", "EFL", "Soccer", KindTeam},
	{SourceESPN, "soccer/esp.copa_del_rey", "Copa del Rey", "CDR", "Soccer", KindTeam},
	{SourceESPN, "soccer/ita.coppa_italia", "Coppa Italia", "CI", "Soccer", KindTeam},
	{SourceESPN, "soccer/ger.dfb_pokal", "DFB-Pokal", "DFB", "Soccer", KindTeam},
	{SourceESPN, "soccer/fra.coupe_de_france", "Coupe de France", "CDF", "Soccer", KindTeam},
	{SourceESPN, "soccer/usa.1", "MLS", "MLS", "Soccer", KindTeam},
	{SourceESPN, "soccer/uefa.champions", "UEFA Champions League", "UCL", "Soccer", KindTeam},
	{SourceESPN, "soccer/uefa.europa", "UEFA Europa League", "UEL", "Soccer", KindTeam},
	{SourceESPN, "soccer/uefa.europa.conf", "UEFA Conference League", "UECL", "Soccer", KindTeam},
	{SourceESPN, "racing/f1", "Formula 1", "F1", "Motorsport", KindMotorsport},
	{SourceESPN, "racing/irl", "IndyCar", "INDY", "Motorsport", KindMotorsport},
	{SourceESPN, "racing/nascar-premier", "NASCAR Cup Series", "NASCAR", "Motorsport", KindMotorsport},
	{SourceESPN, "golf/pga", "PGA Tour", "PGA", "Golf", KindOther},
	{SourceESPN, "mma/ufc", "UFC", "UFC", "MMA", KindOther},
	// TheSportsDB ids checked against its API (lookupleague) in December 2026.
	{SourceTheSportsDB, "4370", "Formula 1", "F1", "Motorsport", KindMotorsport},
	{SourceTheSportsDB, "4486", "Formula 2", "F2", "Motorsport", KindMotorsport},
	{SourceTheSportsDB, "4407", "MotoGP", "MotoGP", "Motorsport", KindMotorsport},
	{SourceTheSportsDB, "4373", "IndyCar Series", "INDY", "Motorsport", KindMotorsport},
	{SourceTheSportsDB, "4393", "NASCAR Cup Series", "NASCAR", "Motorsport", KindMotorsport},
	{SourceTheSportsDB, "4413", "World Endurance Championship", "WEC", "Motorsport", KindMotorsport},
	{SourceTheSportsDB, "4371", "Formula E", "FE", "Motorsport", KindMotorsport},
	// One event per special stage (round lists are complete), plus the
	// rally itself, which is dropped once its stages are listed.
	{SourceTheSportsDB, "4409", "World Rally Championship", "WRC", "Motorsport", KindMotorsport},
	// Race days without times; in 2026 the FIA replaced World RX with
	// the European championship and a one-off World Cup.
	{SourceTheSportsDB, "4730", "World Rallycross", "WORLD RX", "Motorsport", KindMotorsport},
	{SourceTheSportsDB, "4391", "NFL", "NFL", "American Football", KindTeam},
	{SourceTheSportsDB, "4479", "NCAA Division 1 Football", "NCAAF", "American Football", KindTeam},
	{SourceTheSportsDB, "4387", "NBA", "NBA", "Basketball", KindTeam},
	{SourceTheSportsDB, "4388", "NBA G League", "G LEAGUE", "Basketball", KindTeam},
	{SourceTheSportsDB, "4516", "WNBA", "WNBA", "Basketball", KindTeam},
	{SourceTheSportsDB, "4607", "NCAA Division I Basketball (Men)", "NCAAM", "Basketball", KindTeam},
	{SourceTheSportsDB, "4380", "NHL", "NHL", "Ice Hockey", KindTeam},
	{SourceTheSportsDB, "4738", "AHL", "AHL", "Ice Hockey", KindTeam},
	{SourceTheSportsDB, "4916", "ECHL", "ECHL", "Ice Hockey", KindTeam},
	{SourceTheSportsDB, "5159", "OHL", "OHL", "Ice Hockey", KindTeam},
	{SourceTheSportsDB, "5160", "WHL", "WHL", "Ice Hockey", KindTeam},
	{SourceTheSportsDB, "5161", "QMJHL", "QMJHL", "Ice Hockey", KindTeam},
	{SourceTheSportsDB, "4920", "KHL", "KHL", "Ice Hockey", KindTeam},
	{SourceTheSportsDB, "4424", "MLB", "MLB", "Baseball", KindTeam},
	{SourceTheSportsDB, "5085", "International League (AAA)", "IL", "Baseball", KindTeam},
	{SourceTheSportsDB, "4328", "English Premier League", "EPL", "Soccer", KindTeam},
	{SourceTheSportsDB, "4329", "EFL Championship", "EFL", "Soccer", KindTeam},
	{SourceTheSportsDB, "4335", "La Liga", "LALIGA", "Soccer", KindTeam},
	{SourceTheSportsDB, "4331", "Bundesliga", "BUN", "Soccer", KindTeam},
	{SourceTheSportsDB, "4332", "Serie A", "SA", "Soccer", KindTeam},
	{SourceTheSportsDB, "4334", "Ligue 1", "L1", "Soccer", KindTeam},
	{SourceTheSportsDB, "4346", "MLS", "MLS", "Soccer", KindTeam},
	{SourceTheSportsDB, "4350", "Liga MX", "LIGA MX", "Soccer", KindTeam},
	{SourceTheSportsDB, "4480", "UEFA Champions League", "UCL", "Soccer", KindTeam},
	{SourceTheSportsDB, "4481", "UEFA Europa League", "UEL", "Soccer", KindTeam},
	{SourceTheSportsDB, "5071", "UEFA Conference League", "UECL", "Soccer", KindTeam},
	{SourceTheSportsDB, "4416", "NRL", "NRL", "Rugby", KindTeam},
	{SourceTheSportsDB, "4415", "Super League (rugby league)", "SL", "Rugby", KindTeam},
	{SourceTheSportsDB, "4443", "UFC", "UFC", "Fighting", KindOther},
	{SourceTheSportsDB, "4425", "PGA Tour", "PGA", "Golf", KindOther},
	{SourceTheSportsDB, "4554", "PDC Darts", "PDC", "Darts", KindOther},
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
