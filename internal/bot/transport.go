package bot

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"strconv"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/wiothemilo-lang/Umagpbot/internal/remote"
)

// discordgo v0.29 retains rate-limit buckets indefinitely. Interaction callback
// URLs and multipart webhook URLs contain a fresh token for every interaction.
// Fixed shards bound those buckets and keep tokens out of retained map keys.
// Collisions share a conservative limit; all requests still use discordgo's
// global limiter and response headers. Rate-limit errors return to the caller.
func interactionBucket(route, token string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(token))
	return "umagp:" + route + ":" + strconv.Itoa(int(h.Sum32()%64))
}

func (b *Bot) respond(i *discordgo.Interaction, response *discordgo.InteractionResponse) error {
	ctx, cancel := context.WithTimeout(b.ctx, 2500*time.Millisecond)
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
		return nil, err
	}
	var message discordgo.Message
	if err = json.Unmarshal(raw, &message); err != nil {
		return nil, err
	}
	return &message, nil
}

// Acquire both the bucket mutex and its rate-limit delay with cancellation.
// RequestRaw's internal LockBucket uses an unconditional time.Sleep instead.
// Disable automatic retries only here; ordinary channel sends retain the
// session's retry policy so a definite 429 rejection can be retried.
func (b *Bot) interactionRequest(ctx context.Context, method, endpoint, contentType string, body []byte, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bucket := b.Session.Ratelimiter.GetBucket(key)
	for !bucket.TryLock() {
		if err := remote.Wait(ctx, 5*time.Millisecond); err != nil {
			return nil, err
		}
	}
	if err := remote.Wait(ctx, b.Session.Ratelimiter.GetWaitTime(bucket, 1)); err != nil {
		_ = bucket.Release(nil)
		return nil, err
	}
	bucket.Remaining--
	return b.Session.RequestWithLockedBucket(method, endpoint, contentType, body, bucket, 0, discordgo.WithContext(ctx), discordgo.WithRestRetries(0), discordgo.WithRetryOnRatelimit(false))
}
