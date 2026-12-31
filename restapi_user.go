package discordgo

import "encoding/json"

// User-only REST surface. Each method rejects bot sessions where the endpoint
// is client-only, and user sessions surface 401/403/20001/20002 distinctly.

// UserRelationships returns the current user's relationships.
func (s *Session) UserRelationships(options ...RequestOption) ([]*Relationship, error) {
	if s.Account != AccountUser {
		return nil, ErrUserEndpointUnsupported
	}
	body, err := s.RequestWithBucketID("GET", EndpointUserRelationships, nil, EndpointUserRelationships, options...)
	if err != nil {
		return nil, err
	}
	var relationships []*Relationship
	if err = unmarshal(body, &relationships); err != nil {
		return nil, err
	}
	return relationships, nil
}

// UserRelationship returns a single relationship for userID.
func (s *Session) UserRelationship(userID string, options ...RequestOption) (*Relationship, error) {
	if s.Account != AccountUser {
		return nil, ErrUserEndpointUnsupported
	}
	endpoint := EndpointUserRelationship(userID)
	body, err := s.RequestWithBucketID("GET", endpoint, nil, EndpointUserRelationships, options...)
	if err != nil {
		return nil, err
	}
	var relationship Relationship
	if err = unmarshal(body, &relationship); err != nil {
		return nil, err
	}
	return &relationship, nil
}

// UserGuildSettings returns the raw guild settings payload for guildID.
func (s *Session) UserGuildSettings(guildID string, options ...RequestOption) (json.RawMessage, error) {
	if s.Account != AccountUser {
		return nil, ErrUserEndpointUnsupported
	}
	endpoint := EndpointUserGuildSettings(guildID)
	body, err := s.RequestWithBucketID("GET", endpoint, nil, EndpointUserSettings, options...)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(body), nil
}

// UserReadStateAckBulk acknowledges read states in bulk.
func (s *Session) UserReadStateAckBulk(data interface{}, options ...RequestOption) error {
	if s.Account != AccountUser {
		return ErrUserEndpointUnsupported
	}
	_, err := s.RequestWithBucketID("POST", EndpointReadStatesAckBulk, data, EndpointReadStatesAckBulk, options...)
	return err
}
