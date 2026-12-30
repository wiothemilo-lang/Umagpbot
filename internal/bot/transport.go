package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
)

// discordgo v0.29 retains rate-limit buckets indefinitely. Interaction callback
// URLs and multipart webhook URLs contain a fresh token for every interaction.
// Fixed shards bound those buckets and keep tokens out of retained map keys.
// Collisions share a conservative limit; all requests still use discordgo's
// global limiter and response headers.
func interactionBucket(route, token string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(token))
	return "umagp:" + route + ":" + strconv.Itoa(int(h.Sum32()%64))
}

var errResponseUnavailable = errors.New("Discord chưa xác nhận phản hồi")

func (b *Bot) respond(i *discordgo.Interaction, response *discordgo.InteractionResponse) (err error) {
	defer func() {
		if err == nil {
			return
		}
		b.Failures.Add(1)
		name := i.Type.String()
		if data, ok := i.Data.(discordgo.ApplicationCommandInteractionData); ok {
			if _, known := b.defs[data.Name]; known {
				name = data.Name
			}
		}
		// Error strings from net/http and discordgo can contain token-bearing URLs.
		slog.Warn("Discord callback failed", "command", name, "error", safeMessage(err))
	}()
	// Discord's three seconds include Gateway transit and any local work
	// before this function (e.g. saving a modal). Leave time for delivery.
	budget := 2500 * time.Millisecond
	if created, e := discordgo.SnowflakeTimestamp(i.ID); e == nil && len(i.ID) >= 17 {
		budget = min(budget, time.Until(created.Add(2900*time.Millisecond)))
	}
	ctx, cancel := context.WithTimeout(b.ctx, budget)
	defer cancel()
	endpoint := discordgo.EndpointInteractionResponse(i.ID, i.Token)
	bucket := interactionBucket("callback", i.Token)
	body, err := json.Marshal(response)
	if err != nil {
		return err
	}
	_, err = b.interactionRequest(ctx, "POST", endpoint, "application/json", body, bucket)
	return err
}

func (b *Bot) editResponse(ctx context.Context, i *discordgo.Interaction, edit *discordgo.WebhookEdit) (*discordgo.Message, error) {
	endpoint := discordgo.EndpointWebhookMessage(i.AppID, i.Token, "@original")
	bucket := interactionBucket("response", i.Token)
	var raw []byte
	var err error
	if len(edit.Files) > 0 {
		contentType, body, e := discordgo.MultipartBodyWithJSON(edit, edit.Files)
		if e != nil {
			return nil, e
		}
		raw, err = b.interactionRequest(ctx, "PATCH", endpoint, contentType, body, bucket)
	} else {
		var body []byte
		body, err = json.Marshal(edit)
		if err != nil {
			return nil, err
		}
		raw, err = b.interactionRequest(ctx, "PATCH", endpoint, "application/json", body, bucket)
	}
	if err != nil {
		// A smaller payload can recover from an invalid form or oversized file.
		var rest *discordgo.RESTError
		if errors.As(err, &rest) && rest.Response != nil && (rest.Response.StatusCode == 400 || rest.Response.StatusCode == 413) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", errResponseUnavailable, err)
	}
	var message discordgo.Message
	if err = json.Unmarshal(raw, &message); err != nil || message.ID == "" {
		return nil, errResponseUnavailable
	}
	b.firstReply.Do(func() { slog.Info("UmaGP first Discord reply delivered") })
	return &message, nil
}

// Retry just the serialized request, never the command or its transactions.
// RequestWithLockedBucket discards Retry-After for non-JSON 429s, and its
// automatic retry sleeps without observing the interaction deadline.
func (b *Bot) interactionRequest(ctx context.Context, method, endpoint, contentType string, body []byte, key string) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, errResponseUnavailable
		}
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("User-Agent", b.Session.UserAgent)
		req.Header.Set("Authorization", b.Session.Token)
		raw, err := b.sendInteraction(req, key)
		var limit *discordgo.RateLimitError
		if attempt != 0 || !errors.As(err, &limit) || !canWaitForRetry(ctx, limit.RetryAfter) {
			return raw, err
		}
		if err := remote.Wait(ctx, limit.RetryAfter); err != nil {
			return nil, err
		}
	}
}

func (b *Bot) sendInteraction(req *http.Request, key string) ([]byte, error) {
	ctx := req.Context()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bucket := b.Session.Ratelimiter.GetBucket(key)
	for !bucket.TryLock() {
		if err := remote.Wait(ctx, 5*time.Millisecond); err != nil {
			return nil, err
		}
	}
	if err := b.waitInteraction(ctx, bucket); err != nil {
		_ = bucket.Release(nil)
		return nil, err
	}
	bucket.Remaining--
	resp, err := b.Session.Client.Do(req)
	if err != nil {
		_ = bucket.Release(nil)
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		defer bucket.Release(resp.Header)
		return nil, b.interactionLimited(bucket, req.Method, resp)
	}
	if err := bucket.Release(resp.Header); err != nil {
		return nil, errResponseUnavailable
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var api discordgo.APIErrorMessage
		_ = json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&api)
		slog.Warn("Discord interaction rejected", "method", req.Method, "status", resp.StatusCode, "code", api.Code)
		return nil, &discordgo.RESTError{Response: &http.Response{StatusCode: resp.StatusCode, Status: http.StatusText(resp.StatusCode)}}
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, errResponseUnavailable
	}
	return raw, nil
}
