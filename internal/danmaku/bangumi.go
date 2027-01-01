package danmaku

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"utsuri/internal/domain"
)

// Bangumi is a dandanplay work. Its ID is not a bgm.tv subject ID.
type Bangumi struct {
	ID       int64            `json:"animeId"`
	Title    string           `json:"animeTitle"`
	Episodes []BangumiEpisode `json:"episodes"`
}

// Episode numbers can include letters (e.g. SP1). Keep the entire label so
// that a caller can distinguish extras from regular episodes.
type BangumiEpisode struct {
	ID       int64        `json:"episodeId"`
	Title    string       `json:"episodeTitle"`
	Number   episodeLabel `json:"episodeNumber"`
	SeasonID episodeLabel `json:"seasonId"`
}

type episodeLabel string

func (n *episodeLabel) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && (data[0] == '-' || data[0] >= '0' && data[0] <= '9') {
		*n = episodeLabel(data)
		return nil
	}
	return json.Unmarshal(data, (*string)(n))
}

// BangumiBySubject asks for the mapping maintained by dandanplay. No local
// file details or title are needed.
func (c *Client) BangumiBySubject(ctx context.Context, subject int, refresh bool) (Bangumi, error) {
	if subject <= 0 {
		return Bangumi{}, domain.E(domain.CodeInvalidArgument, "danmaku: subject", nil)
	}
	return c.bangumi(ctx, "bgmtv/"+strconv.Itoa(subject), 0, refresh)
}

// BangumiByID looks up the dandanplay work chosen for this subject.
func (c *Client) BangumiByID(ctx context.Context, id int64, refresh bool) (Bangumi, error) {
	if id <= 0 {
		return Bangumi{}, domain.E(domain.CodeInvalidArgument, "danmaku: work", nil)
	}
	return c.bangumi(ctx, strconv.FormatInt(id, 10), id, refresh)
}

func (c *Client) bangumi(ctx context.Context, key string, expected int64, refresh bool) (Bangumi, error) {
	reply := bangumiReply{expected: expected}
	_, err := c.call(ctx, http.MethodGet, "/api/v2/bangumi/"+key, nil, nil, refresh, &reply)
	if err != nil {
		return Bangumi{}, err
	}
	if reply.show == nil {
		return Bangumi{}, domain.E(domain.CodeNotFound, "dandanplay: no mapping", nil)
	}
	return *reply.show, nil
}

// Validate before replacing a cached answer. A successful null mapping is
// distinct from a missing or malformed response.
type bangumiReply struct {
	expected int64
	show     *Bangumi
}

func (r *bangumiReply) UnmarshalJSON(data []byte) error {
	var v struct {
		Show json.RawMessage `json:"bangumi"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	var b *Bangumi
	if err := json.Unmarshal(v.Show, &b); err != nil {
		return err
	}
	if b != nil {
		if b.ID < 0 || r.expected > 0 && b.ID != 0 && b.ID != r.expected {
			return errors.New("invalid dandanplay work ID")
		}
		// A subject lookup can still identify an episode without an anime
		// ID. Do not invent one from the digits of an episode ID.
		if b.ID == 0 {
			if len(b.Episodes) == 0 {
				return errors.New("empty dandanplay response")
			}
			b.ID = r.expected
		}
		b.Title = strings.TrimSpace(b.Title)
	}
	r.show = b
	return nil
}
