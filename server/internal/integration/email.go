package integration

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	dbgen "canopy/server/db/generated"
	"canopy/server/internal/email"
)

// Email is the mail server reminders go through, and where they go.
type Email struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	From     string `json:"from"`
	To       string `json:"to"`
}

type EmailInput struct {
	Email
	On       bool
	Password string // empty keeps the saved one
	Revision int
}

func (s *Service) email(ctx context.Context, ws pgtype.UUID) (Email, saved, error) {
	var e Email
	v, ok, err := s.load(ctx, ws, EmailKind, &e)
	if ok || err != nil {
		return e, v, err
	}
	if s.serverEmail.Host == "" {
		return Email{Port: 587}, saved{Status: Status{Source: None}}, nil
	}
	return s.serverEmail, saved{Status: Status{Source: Server, On: true, HasSecret: s.serverPassword != ""}, secret: s.serverPassword}, nil
}

// EmailStatus reports the settings in use and whether the last email went out.
func (s *Service) EmailStatus(ctx context.Context, ws pgtype.UUID) (Email, Status, error) {
	e, v, err := s.email(ctx, ws)
	if err != nil || !v.On {
		return e, v.Status, err
	}
	if v.unreadable {
		v.Error = "Its password can't be read any more. Press Edit and enter it again."
		return e, v.Status, nil
	}
	since := v.since
	if !since.Valid {
		since = pgtype.Timestamptz{Time: time.Unix(0, 0), Valid: true}
	}
	last, err := s.q.LastEmailAttempt(ctx, dbgen.LastEmailAttemptParams{WorkspaceID: ws, Since: since})
	if errors.Is(err, pgx.ErrNoRows) {
		return e, v.Status, nil
	}
	if err == nil && last.State == dbgen.DeliveryStateFAILED {
		v.Error = "The last email was not sent. " + emailFailure(e, last.ErrorCode.String) + " Press Test to try again."
	}
	return e, v.Status, err
}

// Outbox gives the worker something to send with, or nil when email is off.
func (s *Service) Outbox(ctx context.Context, ws pgtype.UUID) (email.Sender, string, error) {
	e, v, err := s.email(ctx, ws)
	if err != nil || !v.On || v.unreadable {
		return nil, "", err
	}
	return s.sender(e, v.secret), e.To, nil
}

func (s *Service) sender(e Email, password string) *email.SMTPSender {
	return &email.SMTPSender{Host: e.Host, Port: e.Port, Username: e.Username, Password: password, From: e.From, Timeout: s.emailTimeout}
}

func (s *Service) checkEmail(ctx context.Context, ws pgtype.UUID, in EmailInput, needed bool) (Email, string, []byte, error) {
	e := Email{Host: strings.TrimSpace(in.Host), Port: in.Port, Username: strings.TrimSpace(in.Username)}
	fail := func(err error) (Email, string, []byte, error) { return e, "", nil, err }
	if e.Host == "" || len(e.Host) > 253 || strings.ContainsAny(e.Host, "/:@ \t\r\n") && net.ParseIP(e.Host) == nil {
		return fail(invalid("host", "Enter only the mail server's name, such as smtp.example.com."))
	}
	if e.Port < 1 || e.Port > 65535 {
		return fail(invalid("port", "Enter a port between 1 and 65535. Most mail servers use 587."))
	}
	if len(e.Username) > 320 || strings.ContainsAny(e.Username, "\r\n\x00") {
		return fail(invalid("username", "Check the username."))
	}
	for _, a := range []struct {
		field, text string
		into        *string
	}{{"from", in.From, &e.From}, {"to", in.To, &e.To}} {
		address, err := mail.ParseAddress(strings.TrimSpace(a.text))
		if err != nil || len(address.Address) > 320 {
			return fail(invalid(a.field, "Enter an email address, such as garden@example.com."))
		}
		*a.into = address.Address
	}
	old, v, err := s.email(ctx, ws)
	if err != nil {
		return fail(err)
	}
	if v.Revision != in.Revision {
		return fail(changed(v.Revision))
	}
	if e.Username == "" { // no sign-in, so no password to keep
		return e, "", []byte{}, nil
	}
	same := strings.EqualFold(old.Host, e.Host) && old.Port == e.Port
	secret, sealed, err := s.secretFor(ws, EmailKind, "password", in.Password, v, same, needed)
	return e, secret, sealed, err
}

func (s *Service) SaveEmail(ctx context.Context, ws pgtype.UUID, in EmailInput) error {
	e, _, sealed, err := s.checkEmail(ctx, ws, in, in.On)
	if err != nil {
		return err
	}
	return s.save(ctx, ws, EmailKind, in.On, e, sealed, in.Revision)
}

// TestEmail sends one short email with these settings and saves nothing.
func (s *Service) TestEmail(ctx context.Context, ws pgtype.UUID, in EmailInput) (bool, string, error) {
	e, password, _, err := s.checkEmail(ctx, ws, in, true)
	if err != nil {
		return false, "", err
	}
	if err := s.reserveTest(); err != nil {
		return false, "", err
	}
	err = s.sender(e, password).Send(ctx, email.Message{
		To: e.To, Subject: "Canopy can send you email",
		Text:      "This is the test you asked for in Canopy. Your garden reminders will arrive at this address.",
		MessageID: fmt.Sprintf("test-%d@canopy", time.Now().UnixNano()),
	})
	if err == nil {
		return true, "Sent a test email to " + e.To + ".", nil
	}
	code := ""
	var failed *email.DeliveryError
	if errors.As(err, &failed) {
		code, err = failed.Code, failed.Err
	}
	return false, emailFailure(e, code) + " It said: " + clip(err.Error()), nil
}

func emailFailure(e Email, code string) string {
	switch code {
	case "dial":
		return "Canopy could not connect to " + net.JoinHostPort(e.Host, fmt.Sprint(e.Port)) + "."
	case "auth":
		return "The mail server did not accept the username and password."
	case "mail":
		return "The mail server did not accept the From address."
	case "rcpt":
		return "The mail server did not accept the To address."
	}
	return "The mail server did not take the email."
}
