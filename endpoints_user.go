package discordgo

import "net/url"

// Undocumented client-API endpoints. Names/paths are illustrative and must be
// checked against the current Discord client API mirror before use.
var (
	EndpointUserRelationships = EndpointUsers + "@me/relationships"
	EndpointReadStatesAckBulk = EndpointAPI + "read-states/ack-bulk"
)

func EndpointUserRelationship(userID string) string {
	return EndpointUserRelationships + "/" + url.PathEscape(userID)
}

func EndpointUserGuildSettings(guildID string) string {
	return EndpointUsers + "@me/guilds/" + url.PathEscape(guildID) + "/settings"
}
