package vendor

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// fofaSurveyPause is the gap between FOFA survey calls.
var fofaSurveyPause = 3200 * time.Millisecond

type fofaNode struct {
	query  string
	prefix *net.IPNet
}

// searchFOFACovered reads a FOFA query one window at a time.
// Each call asks for fofaSurveyPageSize rows on page 1. A query whose reported
// total is larger is split by IP prefix until each piece fits in that window.
// The walk stops after fofaSurveyQueries calls, or sooner when the account
// reports a smaller non-negative remain_api_query. The returned total is the
// unsplit query's size when FOFA reports one.
func searchFOFACovered(ctx context.Context, client *http.Client, base string, creds Creds, query string) ([]Hit, int, error) {
	budget := fofaSurveyQueries
	if remain, ok := fofaRemainQueries(ctx, client, base, creds); ok && remain >= 0 && remain < budget {
		budget = remain
	}
	if budget == 0 {
		return nil, 0, fmt.Errorf("FOFA: 查询次数已用完")
	}
	queue := []fofaNode{{query: query}}
	var all []Hit
	var matched, seen int
	var note error
	searched := 0
	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			if len(all) == 0 && matched == 0 {
				return nil, 0, err
			}
			return dedupeHits(all), matchedOrSeen(matched, seen), err
		}
		if budget <= 0 {
			note = fmt.Errorf("FOFA: 查询次数已用完")
			break
		}
		node := queue[0]
		queue = queue[1:]
		if searched > 0 {
			if err := waitSurvey(ctx, fofaSurveyPause); err != nil {
				if len(all) == 0 && matched == 0 {
					return nil, 0, err
				}
				return dedupeHits(all), matchedOrSeen(matched, seen), err
			}
		}
		hits, raw, total, err := searchSurveyPage(ctx, client, Bases{FOFA: base}, "fofa", creds, node.query, 1)
		searched++
		budget--
		if err != nil {
			if strings.Contains(err.Error(), "已用完") || (len(all) == 0 && matched == 0) {
				return dedupeHits(all), matchedOrSeen(matched, seen), err
			}
			note = err
			continue
		}
		if node.prefix == nil && total > matched {
			matched = total
		}
		if total > fofaSurveyPageSize {
			children := splitFOFAQuery(query, node.prefix)
			if len(children) == 0 || budget <= 0 {
				all = append(all, hits...)
				seen += raw
				if budget <= 0 {
					note = fmt.Errorf("FOFA: 查询次数已用完")
					break
				}
				continue
			}
			queue = append(queue, children...)
			continue
		}
		all = append(all, hits...)
		seen += raw
	}
	return dedupeHits(all), matchedOrSeen(matched, seen), note
}

func splitFOFAQuery(userQuery string, prefix *net.IPNet) []fofaNode {
	nets := splitFOFAPrefix(prefix)
	out := make([]fofaNode, 0, len(nets))
	for _, n := range nets {
		cp := n
		out = append(out, fofaNode{
			query:  "(" + userQuery + `) && ip="` + cp.String() + `"`,
			prefix: &cp,
		})
	}
	return out
}

// splitFOFAPrefix divides a prefix into 16 next blocks of 4 bits.
// A nil prefix is the whole address space: sixteen IPv4 /4 blocks and sixteen IPv6 /4 blocks.
// IPv4 division stops at /24. IPv6 division stops at /32.
func splitFOFAPrefix(prefix *net.IPNet) []net.IPNet {
	if prefix == nil {
		out := make([]net.IPNet, 0, 32)
		for i := 0; i < 16; i++ {
			out = append(out, net.IPNet{IP: net.IPv4(byte(i<<4), 0, 0, 0).To4(), Mask: net.CIDRMask(4, 32)})
		}
		for i := 0; i < 16; i++ {
			ip := make(net.IP, net.IPv6len)
			ip[0] = byte(i << 4)
			out = append(out, net.IPNet{IP: ip, Mask: net.CIDRMask(4, 128)})
		}
		return out
	}
	ones, bits := prefix.Mask.Size()
	if ones <= 0 || ones+4 > bits {
		return nil
	}
	if bits == 32 && ones >= 24 {
		return nil
	}
	if bits == 128 && ones >= 32 {
		return nil
	}
	base := prefix.IP
	if v4 := base.To4(); bits == 32 && v4 != nil {
		base = v4
	}
	out := make([]net.IPNet, 0, 16)
	for child := 0; child < 16; child++ {
		ip := make(net.IP, len(base))
		copy(ip, base)
		addFOFABits(ip, ones, child)
		out = append(out, net.IPNet{IP: ip, Mask: net.CIDRMask(ones+4, bits)})
	}
	return out
}

func addFOFABits(ip net.IP, ones, value int) {
	for b := 0; b < 4; b++ {
		if (value>>(3-b))&1 == 0 {
			continue
		}
		bit := ones + b
		ip[bit/8] |= 1 << (7 - bit%8)
	}
}
