package config

import (
	"errors"
	"regexp"
)

type ShareUnfurl struct {
	Slack *SlackUnfurl `json:"slack,omitempty"`
	Teams *TeamsUnfurl `json:"teams,omitempty"`
}

type SlackUnfurl struct {
	AppID             string `json:"app_id"`
	TeamID            string `json:"team_id"`
	SigningSecretFile string `json:"signing_secret_file"`
	BotTokenFile      string `json:"bot_token_file"`
}

type TeamsUnfurl struct {
	AppID string `json:"app_id"`
}

var slackID = regexp.MustCompile(`^[A-Z0-9]{3,40}$`)
var teamsAppID = regexp.MustCompile(`(?i)^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func (c Config) validateShareUnfurl() error {
	policy := c.ShareUnfurl
	if policy == nil {
		return nil
	}
	invalid := errors.New("config_invalid_share_unfurl")
	if _, ok := httpsAddress(c.ShareEndpoint()); !ok || c.VideoSharing == nil || policy.Slack == nil && policy.Teams == nil {
		return invalid
	}
	if slack := policy.Slack; slack != nil && (!slackID.MatchString(slack.AppID) ||
		!slackID.MatchString(slack.TeamID) || !validManagementFile(slack.SigningSecretFile, false) ||
		!validManagementFile(slack.BotTokenFile, false)) {
		return invalid
	}
	if teams := policy.Teams; teams != nil && !teamsAppID.MatchString(teams.AppID) {
		return invalid
	}
	return nil
}
